# World machine: emergent outlet arena, snapshot copies, routing index and geometry allocations

Recorded 2026-12-25 before the fix. Status: open until the Wave P3 landing is
proved on the live Paper.

## Problem

The live Paper (`90b9c5e94a79`) heap profile at boot+17 minutes (12:26:52Z) shows
1.62 GB live `inuse_space`, 87.66 GB total `alloc_space` and a 3.94 GiB
`autoputer` RSS high-water mark. Four world-machine sites dominate:

1. `detectEmergentBeatsIndexed` keeps **488.26 MB (29.44 %) live** in
   `outArena`, and allocates 4.76 GB there. Each offbeat item appends its full
   transitive outlet list, and collision items repeat the same large lists.
2. `(*Snapshot).copyMaps` allocates **25.37 GB (28.26 %)**: 13.51 GB in
   `SnapshotCache.ApplyObjects` (a write copies every touched map because a
   `SharedSnapshot` was handed out and nothing says when it was dropped) and
   11.86 GB in `(*Store).Snapshot` clones (`IngestCapturesBatch` 9.38 GB,
   `RecordTextureCaptureScoresBatch` 2.19 GB,
   `DetectAndPromoteEmergentBeats` 0.29 GB). The batch writers clone all maps
   only to stage a few objects.
3. `EvaluateSurpriseRouting` allocates **11.12 GB (12.39 %)**, 8.71 GB of it in
   `buildNewsroomIndex`, on every `CastSurprisesForSources`, even when one to
   five sources are being routed.
4. `effectiveEventGeometryIndexed` and `regionIndex.localRegion` allocate
   **12.83 GB (14.30 %)**: a one-capture `fullScan` builds a map, a slice and a
   cached `indexedEvent` for every event in the scope.

## Evidence

The heap profile numbers above (from the Paper VM). The code paths:
`internal/worldmachine/newsroom.go` (`detectEmergentBeatsIndexed`,
`EvaluateSurpriseRouting`), `snapshot_cache.go`, `capture.go` (batch ingest and
score), `views.go` and `region_index.go` (geometry).

## Belief

All four are waste in shape, not in need:

- Outlet sets repeat, so they should be interned once and unioned as bits.
- A handed-out snapshot needs a copy only while somebody still holds it, so
  holders must say when they finish (refcount and release). A batch writer
  needs a small staging overlay, not a clone.
- Routing needs beats, lessons and forecasts only for candidates that pass the
  surprise threshold; scores, settlements and the Law L9 index are never read.
- Geometry of a non-source-backed event is its own sorted entity list; a full
  scan visits each event once and needs no per-event cache.

## Remaining error

Not measured on the Paper after the change. The belief that the 88 GB and
3.94 GiB are mostly these four sites rests on one profile. Sites left as they
are: `newRegionIndex` still builds a whole-scope `backingsByEvent` per batch,
and a one-capture ingest that meets a forecast neighbour still builds the
whole `buildSourcesByEntity` index.
