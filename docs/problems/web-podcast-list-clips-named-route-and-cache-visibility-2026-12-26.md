# ListPodcastClips explicit routes and warm cache expose clips of hidden stories (2026-12-26)

Status: recorded before the fix, on `web-clip-visibility-standalone` atop
`569a51a54647c92c892a4f9378ba42be5c598cd3`. Not deployed.
Class: red (public disclosure boundary).

## Problem and evidence (static trace of 569a51a546)

`ListPodcastClips` (`internal/platform/podcast_read.go:286-360`) is the public
bulk read used by both `/api/platform/podcast-clips` and the guest-readable
`/internal/platform/published/podcast-clips`. It checks only live
clip/episode/transcript objects and that the episode's feed is in `featured`
(`loadClipsForRoutes`, `:156-283`). It never checks the story route's
publication state or latest version/manifest visibility.

1. **Explicit `?route=` bypass.** The loader (`:313-336`) branches:
   - with routes, `routesToLoad := want` goes straight to
     `loadClipsForRoutes` with no `filterPublicRoutes` call, so naming a
     withdrawn, unpublished, tombstoned, private-latest, superseded-private,
     latest-version-missing, latest-manifest-private/tombstoned/missing,
     missing/tombstoned-route story returns its `clips:<route>` index rows;
   - without routes, `recentPodcastStoryRoutes` (`podcast.go:1727`) now scans
     the 72 h window and applies latest-version visibility, so the unfiltered
     cold path is narrower, but a route can become hidden after the route list
     is cached.
   - The route loop (`:303-311`) also does not skip malformed NUL/invalid-UTF-8
     names before constructing the cache key or index key.

2. **Warm 30 s cache serves revoked clips.** `podcastReadCache` (`:38-148`)
   caches the full `[]PodcastClip` slice for 30 s per key (`*` for unfiltered,
   joined routes for named). On a hit `podcastReadCache.do` returns the slice
   without revalidation, and `ListPodcastClips` (`:337-359`) only applies
   preferred-feed ordering and the limit. Publication withdrawal/private/
   tombstone/version changes do not call `s.podcastCache.reset()` (the reset
   sites are podcast feed/episode/clip/account writes only), so a story that
   was public when warmed keeps returning its clip from the in-process cache
   for up to 30 s. The stored `clips:<route>` podcast index is likewise not
   rewritten on publication changes; only the delivery-time story-route check
   can hide it.
   Concurrent in-flight loads coalesced by `podcastReadCache.do` can finish
   after a withdrawal and would also need bounded delivered-route revalidation
   before returning.

3. **HTTP cache can retain clip-bearing replies 60 s.** The public proxy
   `HandlePlatformPodcastClips` (`internal/proxy/podcast_clips.go:91-145`) sets
   `Cache-Control: public, max-age=60` on every 200 reply without inspecting
   whether `clips` is non-empty. A clip-bearing answer therefore remains
   reusable by a browser/intermediate cache after withdrawal. The internal
   handlers `HandlePodcastClips` (`podcast_handlers.go:95`) and
   `HandleInternalPublishedPodcastClips` (`:108`, guest admission) share
   `servePodcastClips` and the same service path.

4. **Related non-clip links are a separate issue.** `RelatedStories`
   (`publication_related.go:621`, cache hit `:678-699`) memoizes the derived
   story-link list for its 5 m TTL with clips/passages stripped and refilled;
   non-clip `Links` are not revalidated against current story visibility on a
   hit. Recorded separately in
   `web-related-cache-stale-nonclip-links-2026-12-26.md`, not changed here.

## Objective

Reuse the authoritative batched `filterPublicRoutes` / latest-version check:

- filter explicit/named ListPodcastClips route names once before loading;
- keep unfiltered route discovery on `recentPodcastStoryRoutes` and preserve
  its 72 h window;
- revalidate the distinct stored `StoryRoute` values of the bounded delivered
  clip slice on every response (including warm-cache hits, coalesced stale
  loads and stale clip indexes), using one batched route/latest visibility
  read, never a front rescan or per-clip query; drop withheld clips; on a
  visibility lookup error fail the read closed rather than serve unverified
  clips;
- preserve older public explicit-route positives, newer-public superseded
  positives, featured-feed filtering, standalone featured episode reads and
  unrelated clips/passages;
- make clip-bearing public ListPodcastClips proxy replies `no-store` while
  keeping clip-free complete replies `public, max-age=60`, and existing
  malformed route behavior safe;
- leave `podcastReadCache`'s existing singleflight/reset fence intact and
  collect only the bounded delivered routes on hits.

## Manifest policy assumptions and security scope

A route is public when its active `choir.public_route` targets a live
publication whose metadata state is `published` or `merged`, whose latest
`has_version` target is live, and whose latest `has_manifest` target is live and
has an access policy where `visibility` is `public` and `route` is empty or
`public` (`publicationAccessPolicyAllowsPublicRoute`). The latest version
decides; a superseded older public version does not rescue a private/tombstoned
latest version or manifest. Missing or tombstoned versions, manifests and
manifest edges fail closed. This assumes the publication/version/manifest graph
is written by the existing publish/merge/withdraw/tombstone paths; the check
does not re-verify signatures or owner mode, matching the front list's access
rule.

Availability on lookup error: for `ListPodcastClips` a visibility lookup error
fails the read (corpusd returns an error/HTTP 500; the proxy returns 502
`no-store` for the public route) rather than serving cached or unverified
clips. Ask/Related drop clip fields fail-closed while preserving stories, takes,
links and featured passages; direct `ReadPublishedPodcast` clip reads return
the read error (HTTP 500) rather than clip fields. Accuracy of the security
scope: this closes Ask, Related (cached and fresh), direct clip reads, and bulk
ListPodcastClips named/unfiltered/guest/public plus warm service and proxy HTTP
caches. It does not close citation/anchor resolution that calls
`readCanonicalPodcastClip` directly, uploaded distribution-take target
overrides, or the separately recorded Related stale non-clip Links cache.

## Belief and remaining error

Static call-chain and SQL reading only; no local Go build or test is run.
Staging is not checked. Pre-fix caches already populated with clip-bearing
ListPodcastClips answers can remain until their existing 60 s max-age expires;
in-process 30 s cache entries are revalidated on delivery after this fix.
