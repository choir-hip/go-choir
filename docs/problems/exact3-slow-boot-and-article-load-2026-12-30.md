# Exact 3 slow boot and article load: podcast-clips N+1, uncached public reads, and client state serialization

Recorded 2026-12-30 before/with the server-side fix. Status: server-side
podcast-clips N+1 and public read Cache-Control fixed in this wave; client-side
state serialization and shell payload remain open for the Exact 3 client wave.

## Problem

Measured Exact 3 Web and Mobile boot, Paper load, and article open/swipe
latencies are far slower than interactive targets:

- **Boot:** 3.6 s on Mac / 7.3 s under 4x CPU throttle, dominated by
  `GET /api/platform/podcast-clips?limit=200` taking **2.6 s to 4.8 s TTFB** on
  cache miss.
- **Paper load:** 1.2 s on Mac / 3.6 s under 4x CPU throttle.
- **Story open / swipe:** 350 to 425 ms on Mac / 1.6 s to 1.7 s under 4x CPU
  throttle.

## Evidence

1. **Server-side N+1 in `recentPodcastStoryRoutes` (`internal/platform/podcast.go`):**
   Every cache miss (`podcastReadCacheTTL = 30s`) scanned recent
   `choir.publication` rows in the 72-hour window and called
   `latestVersionIsPublic(ctx, og, pub.CanonicalID)` sequentially per story.
   Each story triggered 4 sequential Store B SQL round trips (`ListEdgesByKind`
   for `has_version`, `GetObject` for version, `ListEdgesByKind` for
   `has_manifest`, `GetObject` for manifest). Across hundreds of 72h stories
   that produced ~1,000 to 2,000 sequential DB queries every 30 seconds,
   blocking callers whenever the 30 s TTL expired.
2. **Missing HTTP `Cache-Control` on public Store B reads (`internal/proxy/platform_public.go`):**
   `HandlePlatformPublicationResolve` and `HandlePlatformFrontStories` sent no
   `Cache-Control` header at all, unlike `HandlePlatformPublishedAsk` and
   `HandlePlatformPodcastClips` (`public, max-age=60`). Every article reopen,
   back-navigation, or Paper tab reload forced a fresh network round trip.
3. **Client-side Exact 3 overhead (tracked separately):**
   `$hold` / `state` / `appEsmSync` runs `JSON.stringify` over the ~750 KB
   `clips` payload during state transitions, and initial boot transfers a
   2.04 MB inline `shell.html`.

## Belief

- Replacing the per-story `latestVersionIsPublic` loop in
  `recentPodcastStoryRoutes` with batched `publishedVersionsOf` +
  `og.GetObjects` + `og.ListEdgesFromAnyChecked` reduces hundreds of stories
  from ~2,000 sequential SQL round trips to ~5 batched queries per metadata
  batch, and stale-while-revalidate on `podcastReadCache` (fenced by `gen` so
  `reset()` never serves stale data after writes/delistings) removes 30 s
  cache-expiry latency spikes.
- Adding `Cache-Control: public, max-age=60, stale-while-revalidate=300` to
  normal 200 `/api/platform/publications/resolve` (with `no-store` for
  `view=nav` live revision polls and error responses) and
  `Cache-Control: public, max-age=30, stale-while-revalidate=120` to 200
  `/api/platform/publications/front` lets browser and mobile HTTP caches absorb
  reopens and back-navigation without risking stale polls or cached errors.

## Remaining error

- Post-deploy staging TTFB for `GET /api/platform/podcast-clips?limit=200` and
  repeat-navigation latency for `/api/platform/publications/resolve` and
  `/api/platform/publications/front` are not yet measured on `https://choir.news`.
- Client-side `JSON.stringify` of the 750 KB `clips` state and the 2.04 MB
  inline `shell.html` remain open and need a separate Exact 3 client fix.
