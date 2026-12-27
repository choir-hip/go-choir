# Web main exposes podcast clips whose story is no longer publicly readable (2026-12-26)

Status: recorded before the fix, on `web-clip-visibility-standalone` at
`e3ad8eaa150976e6e31dcc363f9c119b289c5e2f` (Web main). Not deployed.
Standalone port of the problem recorded in `ebd270421dc06f75adb8e79a35b8301f11628ee1`;
this record and its forecast are distinct so the original branch's claim does
not conflict when integrating.
Class: red (public disclosure boundary).

## Problem and evidence (static trace of e3ad8eaa15)

`hydrateFeaturedPodcastClips` (`internal/platform/published_ask.go:318-429`)
checks that the clip, episode and transcript objects are live and owned by the
podcast owner and that the episode's feed is in `featured`, but never checks the
stored clip `StoryRoute` against the publication object graph. It returns
`ClipID`, `StoryRoute`, `AudioURL`, `Quote` and `Handle` (`:413-426`). Both
public lossy read paths call it:

1. **Ask** (`public_ask.go`, `published_ask.go`):
   - `AskPublished` / `AskPublishedFor` (`published_ask.go:564-571`) call
     `SearchVectorPodcastClips` (`:743`), then assign
     `out.PodcastClips = s.hydrateFeaturedPodcastClips(...)` (`:1041`).
   - `SearchVectorPodcastClips` uses `vecPodcastClipEligibleSQL`
     (`vector_content.go:76-78`), which checks only live clip/episode/transcript
     objects, never publication state, route state or the latest manifest's
     access policy.
   - `HandleInternalPublishedAsk` (`handlers.go:424-448`) writes the response
     as JSON directly (`:437`, `:447`); no output filter strips clip fields.
   - Public proxy `GET /api/platform/publications/ask` (`proxy/handlers.go:1203-1205` ->
     `platform_public.go:207`) decodes `PublishedAsk`, calls `getPlatformJSON`
     (`:560-581`) and writes `out` unchanged. A complete answer gets
     `Cache-Control: public, max-age=60` (`:259-262`; `publicAskCacheControl`
     `:198`). There is no in-process ask response cache.

2. **Related** (`publication_related.go`, `publication_related_extensions.go`):
   - `RelatedStories` (`publication_related.go:621`) -> `relatedWalk`
     (`:661`) -> `relatedPodcastCandidates`
     (`publication_related_extensions.go:584-630`).
   - `podcastsNearVersion` (`:464`) reads `vec_podcast_clips` with the same
     object-only eligibility SQL. The walk's in-process cache stores story links
     with `PodcastClips`/`PodcastPassages` cleared (`publication_related.go:755-762`);
     every cached hit (`:678-699`) and cache miss (`:763-779`) refills podcast
     fields from `relatedPodcastCandidates`, so the stale cache does not filter
     them.
   - `HandleInternalRelatedStories` (`publication_related.go:1302-1332`) writes
     the response directly (`:1331`).
   - Public proxy `GET /api/platform/publications/related`
     (`proxy/handlers.go:1206-1208` -> `platform_related.go:25`) decodes
     `RelatedStories` (`platform_related.go:52-53`) and writes it unchanged.
     A complete answer gets `Cache-Control: public, max-age=300`
     (`platform_related.go:70-74`; `relatedCacheControl` `:14`).

A withdrawn, unpublished, tombstoned, unpublished-route, latest-private,
latest-version-missing, latest-manifest-tombstoned/missing or delisted-show
story therefore still yields its clip quote, audio URL, story route, clip id
and `podcast:clip:` handle on both public responses. The direct clip read
(`podcast_citable.go:337-378`) also lacks the story-visibility gate on Web
main, and Web main does not yet have the frozen candidate's
`filterPublicRoutes` / `latestVersionsPublic` / `liveObjectIDs` /
`firstEdgeTargetsOf` helpers (`podcast.go`), nor the batched fail-closed latest
manifest check used by the unfiltered clip route scan.

## Objective

Port only the necessary visibility dependency onto Web: a batched
`latestVersionsPublic` / `firstEdgeTargetsOf` / `liveObjectIDs` and
`filterPublicRoutes` that fail closed on missing/tombstoned versions, missing
or tombstoned manifests, private manifest policy, superseded newest versions,
withdrawn/unpublished publications and delisted routes; use it once per
response over the distinct stored clip story routes in
`hydrateFeaturedPodcastClips` before any clip-derived field is returned (Ask,
Related cached and fresh, including stale vector index rows), gate the direct
clip read the same way while preserving episode reads, and make proxy Ask and
Related responses that contain `podcast_clips` `Cache-Control: no-store` so a
new response cannot be reused after withdrawal (clip-free complete answers keep
their 60 s and 300 s cacheability). Preserve unrelated stories, takes, links,
featured passages and positive visible controls.

## Belief and remaining error

Confirmed by static call-chain and SQL reading only; no local Go build or test
is run. Staging is not checked. Pre-fix browser or intermediate HTTP caches may
retain an already-cached clip-bearing answer until its old `max-age` expires:
complete Ask answers were cacheable for 60 s and complete Related answers for
300 s. Partial/capped/vector-unanswered Ask answers and partial/off Related
answers were already `no-store`; the new rule adds clip-bearing complete
answers to `no-store` and leaves clip-free complete answers at 60 s/300 s.
A visibility read failure in `hydrateFeaturedPodcastClips` drops clips (fail
closed) without failing or marking partial the rest of the Ask/Related answer,
so stories, takes, links and featured passages stay and the resulting
clip-free answer follows the normal 60 s/300 s cache policy; a failed direct
clip visibility read returns the read error (500) rather than clip fields.
Article citation/anchor resolution and uploaded distribution-take target
overrides are separate gaps; the explicit-route `ListPodcastClips` path and its
30 s read cache were outside this Ask/Related-and-direct-read port and are fixed
in the follow-up
`docs/problems/web-podcast-list-clips-named-route-and-cache-visibility-2026-12-26.md`.
