---
date: 2026-12-26
title: ListPodcastClips named routes and warm caches hide clips of hidden stories and stop caching clip replies
class: red
---
What: `ListPodcastClips` (`internal/platform/podcast_read.go`) now skips
malformed NUL/newline/invalid-UTF-8 route names (returning an empty list when
only malformed routes were named), filters explicit named routes through the
portable batched `filterPublicRoutes` before loading clip indexes, and after
preferred-feed ordering and the limit revalidates the distinct stored
`StoryRoute` values of the bounded delivered clip slice through the same
authoritative batched `filterPublicRoutes` call on every response. A warm 30 s
`podcastReadCache` hit, a coalesced stale load, or a leftover `clips:<route>`
index therefore cannot serve a clip of a withdrawn, unpublished, tombstoned,
missing/tombstoned-route, latest-private, superseded-private,
missing/tombstoned-version, private/tombstoned/missing-manifest or
unfeatured/delisted-feed story. A visibility lookup error fails the read
closed. The public proxy `HandlePlatformPodcastClips`
(`internal/proxy/podcast_clips.go`) marks clip-bearing 200 replies, unreadable
200 replies and non-200/error replies `no-store`, while complete clip-free
200 replies keep `public, max-age=60`. Unfiltered 72 h route scan, older public
explicit-route positives, newer-public superseded positives, featured-feed
filtering, standalone featured episode reads, malformed-route isolation and
`podcastReadCache`'s existing singleflight/reset fence are preserved.
Why: [ListPodcastClips explicit route/cache problem](../problems/web-podcast-list-clips-named-route-and-cache-visibility-2026-12-26.md)
and [clustering assessment](../problems/web-podcast-clip-visibility-clustering-2026-12-26.md).
Follow-up to the Ask/Related/direct clip visibility port in
`569a51a54647c92c892a4f9378ba42be5c598cd3`; Related stale non-clip Links are
recorded separately in
[the Related cache problem](../problems/web-related-cache-stale-nonclip-links-2026-12-26.md)
and not changed here.
Proof: Not proved. No local Go build, `go test` or race suite was run per lane
brief; lane CI on this branch selects `TestWebListPodcastClipsVisibilityAndWarmCache`,
`TestWebListPodcastClipsOlderPublicNamedPositiveAndWindow`,
`TestWebListPodcastClipsFeaturedFeedAndEpisodeControls`,
`TestWebListPodcastClipsGuestAndHostHandlersHideWarmRevokedClips`,
`TestWebListPodcastClipsSkipsMalformedNamedRoutes`,
`TestWebListPodcastClipsConcurrentWarmHitsAfterWithdrawal` in `internal/platform`
(split-test discovery) and `TestWebPlatformPodcastClipsClipResponsesAreNoStore`
in `internal/proxy` (whole package). Existing singleflight/reset fence tests
remain unchanged.
Replaced: Explicit named routes went straight into `loadClipsForRoutes` without
story visibility; cached results (30 s) were returned without route
revalidation on hits or coalesced loads; the proxy gave every 200 public
10 s cache. `filterPublicRoutes` was already ported for Ask/Related/direct
clip reads in `569a51a546`.
Undo: Revert the runtime commit. No stored data changes. Pre-fix HTTP caches may
still hold a clip-bearing ListPodcastClips answer until its old 60 s max-age
expires.

### Red change record

- Conjecture delta. Applying the authoritative batched named-route filter at
  load and revalidating bounded delivered stored clip routes on every response
  closes the ListPodcastClips explicit-route, guest/public and warm-cache clip
  disclosure without a front rescan; marking clip-bearing proxy replies
  `no-store` prevents new HTTP cache replay after withdrawal.
- Protected surfaces. Public `/api/platform/podcast-clips`, internal/proxy
  `HandlePodcastClips` and guest `/internal/platform/published/podcast-clips`,
  clip `StoryRoute` visibility, `podcastReadCache` delivery path, featured
  feed filtering and proxy cache policy. Tests:
  `TestWebListPodcastClipsVisibilityAndWarmCache`,
  `TestWebListPodcastClipsOlderPublicNamedPositiveAndWindow`,
  `TestWebListPodcastClipsFeaturedFeedAndEpisodeControls`,
  `TestWebListPodcastClipsGuestAndHostHandlersHideWarmRevokedClips`,
  `TestWebListPodcastClipsSkipsMalformedNamedRoutes`,
  `TestWebListPodcastClipsConcurrentWarmHitsAfterWithdrawal`,
  `TestWebPlatformPodcastClipsClipResponsesAreNoStore`.
- Evidence class. Static reading and call-chain trace only until lane CI;
  staging unproved.
- Prior cache window and partial failure behavior. Before this change the
  in-process `podcastReadCache` served a stored clip slice for up to 30 s per
  key without visibility revalidation and the public proxy answered 200 with
  `Cache-Control: public, max-age=60` even when clips were present, giving a
  browser/intermediate cache another 60 s; old already-cached responses remain
  until expiry. Now every ListPodcastClips response revalidates only its
  bounded delivered distinct stored story routes (after preferred ordering and
  limit, at most 300 clips) once via `filterPublicRoutes`; a lookup error fails
  the read (corpusd 500; proxy 502 `no-store`) instead of serving cache or
  unverified clips. Ask/Related lookup errors still drop clips fail-closed while
  preserving stories/takes/links/passages and leave a clip-free complete
  response at 60 s/300 s; direct clip visibility errors return 500. Partial or
  malformed route input is skipped; a read with only malformed named routes
  returns an empty 200 and does not fail a valid sibling.
- Heresy delta. No new writer, store, cache, switch or background job; the
  existing cache singleflight/reset fence is unchanged and cached slices are
  filtered into a new slice, never mutated.
- Manifest policy assumptions. Public means active `choir.public_route` ->
  live `choir.publication` with state `published` or `merged` -> live latest
  `has_version` version -> live latest `has_manifest` manifest whose
  `access_policy` has `visibility: public` and route empty or `public`
  (`publicationAccessPolicyAllowsPublicRoute`). The latest version decides;
  missing/tombstoned version or manifest or missing manifest edge fails closed;
  signatures/owner mode are not rechecked, matching the front list's rule.
- Rollback. Revert the runtime commit; no stored data changes.
- Residual. Pre-fix HTTP caches can retain old ListPodcastClips answers for
  their existing max-age until expiry. The 30 s in-process cache still holds
  hidden clips until TTL, but every delivered response revalidates its bounded
  routes; revalidation adds up to one route metadata lookup per distinct
  delivered route (bounded by the request limit, at most 300) plus batched
  publication/version/manifest reads per response with clips, not a front or
  clip-index rescan. Related stale non-clip Links remain the separately
  recorded problem (`web-related-cache-stale-nonclip-links-2026-12-26.md`, 5 m
  cache TTL plus 300 s HTTP cache for clip-free answers). Article
  citation/anchor resolution calling `readCanonicalPodcastClip` directly and
  uploaded distribution-take target overrides remain separate gaps. Featured
  transcript passages and standalone episode reads stay public by design when
  a story is hidden.
- Security scope including direct read. This pair of commits covers Ask clips
  (cached/fresh), Related clips (cached/fresh), direct `ReadPublishedPodcast`
  clip reads, and ListPodcastClips named/unfiltered/guest/public/host paths
  plus warm service and proxy HTTP caches. It does not cover citation/anchor
  clip resolution, distribution target overrides, or Related non-clip story
  Links cache.
- Postdeploy proof. On staging, a public clips reply with clips carries
  `Cache-Control: no-store` while a clip-free reply keeps `max-age=60`; a
  withdrawn-story refusal is proved by lane CI only. Run
  `scripts/check-live-paper-health` after deploy.
