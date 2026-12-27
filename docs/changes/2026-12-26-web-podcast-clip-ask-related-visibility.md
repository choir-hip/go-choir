---
date: 2026-12-26
title: Web Ask and Related drop podcast clips of hidden stories and stop caching clip responses
class: red
---
What: `hydrateFeaturedPodcastClips` (`internal/platform/published_ask.go`) now
batches the distinct stored clip story routes through `filterPublicRoutes`
once per response, before any clip-derived field is returned, and drops a clip
unless its own stored story route is publicly readable. `AskPublished` and
`RelatedStories` therefore no longer expose `clip_id`, `story_route`,
`audio_url`, `quote` or the `podcast:clip:` handle for clips of a withdrawn,
unpublished, tombstoned, missing-route, tombstoned-route, latest-private,
superseded-by-private, latest-version-tombstoned/missing,
latest-manifest-private/tombstoned/missing, or delisted-show story, including
the memoized Related cache-hit refill and fresh walk against a stale vector
index. Web main's missing dependency is ported minimally: `latestVersionsPublic`,
`liveObjectIDs`, `firstEdgeTargetsOf` and `filterPublicRoutes`
(`internal/platform/podcast.go`), with `recentPodcastStoryRoutes` switched to
the batched fail-closed latest check; no other podcast train feature is
ported. `ReadPublishedPodcast`'s clip branch now applies the same story-route
check while episode transcript reads stay public by design. The public proxy
(`internal/proxy/platform_public.go`, `platform_related.go`) now sets
`Cache-Control: no-store` on any Ask or Related response whose `podcast_clips`
is non-empty; complete clip-free answers keep `public, max-age=60` (Ask) and
`public, max-age=300` (Related), and partial/capped/off answers stay
`no-store`.
Why: [the Web parity problem](../problems/web-podcast-clip-ask-related-visibility-parity-2026-12-26.md).
Standalone port of `ebd270421d` / `3c947ed134` / `7acff7ffa2`; its own
precommit claim is
`docs/calibration/claims/20261227T0129Z-web-podcast-clip-ask-related-parity.md`
so the original branch claim cannot conflict.
Proof: Not proved. No local Go build, `go test` or race suite was run, per the
lane brief; lane CI on the standalone branch runs `TestWebPodcastClipVisibilityInAskAndRelated`
in `internal/platform` (split-test discovery includes it) and
`TestWebPlatformClipResponsesAreNoStore` in `internal/proxy` (whole package).
Replaced: Ask/Related clip hydration checked only the featured feed and live
clip/episode/transcript objects; Web direct clip reads skipped story
visibility; complete Ask/Related proxy answers were always cacheable (60 s/300 s)
even when they carried clips. The Related cache already stores story links
only and refills podcasts per request; both paths now use the filtered
hydration. Web had no `filterPublicRoutes`/`latestVersionsPublic`; the
unfiltered clip route scan used per-row `latestVersionIsPublic` and could
accept a tombstoned manifest object.
Undo: Revert the runtime commit. No stored data changes. Existing HTTP caches
that already hold a pre-fix clip-bearing answer may keep serving it until its
old 60 s/300 s max-age expires.

### Red change record

- Conjecture delta. Reusing a batched fail-closed `filterPublicRoutes` check in
  `hydrateFeaturedPodcastClips` and `ReadPublishedPodcast` closes public Ask,
  Related (cached and fresh) and direct clip story-visibility leaks on Web,
  and marking new clip-bearing proxy answers `no-store` prevents their reuse
  after withdrawal. Tests:
  `TestWebPodcastClipVisibilityInAskAndRelated`,
  `TestWebPlatformClipResponsesAreNoStore`.
- Protected surfaces. Public `/api/platform/publications/ask` and
  `/api/platform/publications/related` responses (and their corpusd handlers),
  direct `/internal/platform/published/podcast` clip reads, podcast clip
  disclosure boundary, related story-link cache refill and proxy response
  cache policy.
- Evidence class. Static reading and call-chain trace only until lane CI;
  staging unproved.
- Prior cache window and partial failure behavior. Before this change complete
  Ask answers were `public, max-age=60` and complete Related answers
  `public, max-age=300`, so a clip-bearing response could be reused for that
  window after withdrawal; partial/capped/vector-unanswered Ask and partial/off
  Related were already `no-store`. Now clip-bearing complete answers are
  `no-store`, clip-free complete answers stay 60 s/300 s, and those partial
  paths keep `no-store`. A visibility read error in clip hydration fails closed
  by dropping all clips without failing or marking partial the answer's
  stories, takes, related links or featured passages; that clip-free answer
  keeps the normal 60 s/300 s cache policy. A visibility read error on a direct
  clip read returns the read error (HTTP 500) rather than clip fields.
- Heresy delta. No new writer, store, cache or switch; only a read predicate
  and a proxy cache header for clip-bearing answers.
- Rollback. Revert the runtime commit.
- Residual. Article citation rendering and publish-time anchor resolution still
  call `readCanonicalPodcastClip` directly; uploaded distribution takes and
  source-take overrides are unchanged; both were recorded as separate gaps on
  the original branch. Web's explicit-route `ListPodcastClips` path and its
  30 s corpusd read cache were not gated by this first standalone port (they
  were not Ask/Related or direct `ReadPublishedPodcast`); they are fixed by the
  follow-up change `2026-12-26-web-list-clips-visibility-cache.md`. The
  existing browser/edge cache window for old pre-fix responses remains until
  expiry.
  Featured transcript passages and standalone episode reads remain public by
  design when a story is hidden. Visibility adds one batched
  `filterPublicRoutes` read per clip-bearing Ask/Related response and one per
  direct clip read, never one per clip; a clip-free response skips it only when
  no clip candidates remain.
- Postdeploy proof. On staging, a public Ask and a public Related answer on a
  story with a featured clip still include the public clip with
  `Cache-Control: no-store`; a clip-free complete answer keeps its public
  max-age. A withdrawn-story refusal is proved by lane CI only (no live story
  is withdrawn for a drill). Run `scripts/check-live-paper-health` after the
  deploy.
