# RelatedStories cache serves stale non-clip story Links after visibility changes (2026-12-26)

Status: recorded during the Web podcast clip visibility follow-up on
`web-clip-visibility-standalone` atop `569a51a54647c92c892a4f9378ba42be5c598cd3`.
Not fixed here; recorded separately so it does not expand the clip-disclosure
fix.
Class: red (stale public response field; non-clip link metadata).

## Problem and evidence (static trace of 569a51a546)

`RelatedStories` (`internal/platform/publication_related.go:621`) computes
related story links and caches them in `relatedCache` with TTL 5 m
(`defaultRelatedTuning`, `:167`). The cache key is the publication id, latest
revision, mode and limit; before storing, the walk strips `PodcastClips` and
`PodcastPassages` (`:755-762`), keeping `Links` (including route, title, dek,
reason and shared counts).

On a cache hit (`relatedWalk`, `:678-699`), the entry is copied as-is and only
podcast fields are refilled through `relatedPodcastCandidates`; each cached
`Links` row is not checked again against the linked publication's current
state/route/version/manifest visibility. If a linked story is withdrawn,
unpublished, tombstoned, made latest-private, loses its manifest/version, or is
delisted within that 5 m TTL, the cached answer can still name its route, title
and derived counts. The proxy's 300 s cache for a clip-free complete answer can
extend that window for the already-cached HTTP copy (`platform_related.go`).
The version-to-publication memo (`:343-355`) is immutable and not a source of
staleness.

This is related to the common podcast visibility issue but is **not** the
podcast clip disclosure fixed by `569a51a546` or the ListPodcastClips cache
fix; the Related cache already strips revocable clip fields and refills them
with visibility filtering.

## Belief and remaining error

Static reading only; no runtime test or staging check. Needs its own decision:
either revalidate the bounded cached `Links` routes with the authoritative
visibility predicate on a cache hit (matching the bounded-delivered-route
approach for clips) or stop serving story links from the answer cache and
recompute; must also consider the `relatedFloorPool` 2 m cached pool. Not
changed by the current clip fix.
