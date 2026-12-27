# Clustering assessment: public podcast clip visibility on Web (2026-12-26)

Status: recorded on `web-clip-visibility-standalone` atop
`569a51a54647c92c892a4f9378ba42be5c598cd3` (Web main plus the prior Ask/Related
parity fix) before the next fix. Static reading only; no local build or test.
Class: red (repeated public disclosure boundary defects in one subsystem).

## What clustered

Three public clip-visibility defects were found in the same podcast subsystem
within one review cycle:

1. **Ask / Related clip hydration** (`internal/platform/published_ask.go`)
   returned a clip's quote, audio URL, story route, clip id and handle without
   checking whether the clip's stored story route is publicly readable. Fixed on
   this lane in `569a51a546` with a batched `filterPublicRoutes` call; both
   Related's memoized story-link cache refill and fresh walk now filter clips.
2. **Direct clip read** (`internal/platform/podcast_citable.go`) returned a
   clip by id without the story visibility check on Web main (the frozen
   podcast candidate already had it). Fixed in the same `569a51a546` commit for
   the clip branch only; standalone featured episode reads stay public.
3. **Bulk public clips read** (`internal/platform/podcast_read.go`
   `ListPodcastClips`) still bypasses story visibility:
   - explicit `?route=` names go straight to `loadClipsForRoutes` with no
     `filterPublicRoutes` call, so a hidden story's clip index is served;
   - the 30 s `podcastReadCache` stores the unfiltered clip slice and returns it
     on a hit even after a story is withdrawn, made private, tombstoned, has a
     private/tombstoned/missing latest manifest, or is delisted;
   - the public proxy route (`internal/proxy/podcast_clips.go`) marks every
     200 reply `public, max-age=60` even when it carries clips, and the internal
     guest/public handlers share the same service read.

## Common structural cause

Public clip reads each reconstructed access checks separately: live
clip/episode/transcript objects and a listed/featured feed, sometimes with a
publication check on one path, sometimes not. The authoritative rule is the
active public route -> live published/merged publication -> live latest
version -> live manifest whose access policy allows a public route. Clip caches
also stored revocable clip fields without revalidating the stored story route
at delivery time, and HTTP caches could retain them.

## Chosen structural response (narrow)

- Keep one authoritative batched check: `filterPublicRoutes` (already ported
  in `569a51a546` with `latestVersionsPublic`, `liveObjectIDs`,
  `firstEdgeTargetsOf`).
- Reuse it for explicit/named ListPodcastClips routes before loading clips and
  for the stored `StoryRoute` of bounded delivered clips on every response,
  including warm-cache and stale-index hits. Do not rescan the front or reload
  every cached row; revalidate only the delivered slice (bounded by the request
  limit, at most 300).
- Preserve unfiltered 72 h window semantics, older public explicit-route
  positives, featured-feed filtering, and standalone episode reads.
- Add `no-store` on clip-bearing public proxy ListPodcastClips replies while
  preserving `public, max-age=60` for clip-free complete replies.
- Keep the fix inside the existing Web podcast visibility helpers and proxy
  handler; do not import the wider podcast train (Show pages, catalog,
  priorities, indexes).

## Separate problems (not bundled here)

- **Related stale non-clip Links**: the Related answer cache stores story links
  and serves them on cache hits without re-checking each linked story's current
  visibility; recorded separately in
  `web-related-cache-stale-nonclip-links-2026-12-26.md`.
- Article citation/anchor resolution and uploaded distribution-take target
  overrides are already recorded separate gaps from the original branch and
  remain unchanged.

## Next check

For this bulk-read cluster, prove named/unfiltered warm-cache and cold paths,
guest/public handlers, stale `clips:` indexes, proxy `no-store`, positive older
public controls, featured-feed filtering, episode controls, existing
singleflight/reset fence tests, and concurrent hits after withdrawal. Lane CI is
the proof; no local Go build or test is run.
