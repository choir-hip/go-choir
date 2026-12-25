# Story frames scan every source once per forecast, and a write copies every map (2026-12-25)

Standing: built | kind: happened | settled-by: a 30 s CPU and heap profile of the live Paper after the deploy, claim 20261225T0704Z-prominence-and-clone-leave-the-paper-profile.

Mutation class: orange.

## Problem

Live Paper, 2026-12-25 06:50Z, commit 066591769, boot minute 11, 30 s CPU
profile (63.33 s of samples, 2.11 cores), live heap 1,558.54 MB, alloc_space
140.30 GB, autoputer RSS 3.40 GiB (high water 4.33 GiB):

- `StoryRelatedAndPredictions` 29.32% of CPU, `ProminenceCheck` 21.63%; inside
  it `IsOwnerPrivateSource` 41.97% and `runtime.mapaccess2` 43.28%.
- `(*Snapshot).clone` 45.59 GB (31.73% of allocations), 684.48 MB of the live
  heap (43.92%), 10.15% of CPU: 36.97 GB from `Store.Snapshot`, 8.62 GB from
  `SnapshotCache.ApplyObjects`.

## Cause

`ProminenceCheck` reads every backing in the scope, and tests each source for
owner privacy, once per forecast, including forecasts already settled. Callers
that only read took a full copy of the snapshot. A write after a shared read
copied all eight maps to change one.

## Change

One source index per `StoryRelatedAndPredictions` call, and none for a settled
forecast. A write copies only the maps it changes. Read-only callers take
`SharedSnapshot`.

## Remaining error

- `IngestCapturesBatch` and the capture-score paths still copy: they write into
  the snapshot they hold. `newsroom.go`, `egress_read.go`, `laneci` and
  `wm_newsroom.go` were not audited here.
- A write that follows a shared read now copies the maps it touches; readers
  moved to `SharedSnapshot` make that more frequent. The net allocation is not
  measured live.
- `StoryProminenceScore` still scans once per horizon. `neighborhoodFiltered`
  in the same call still ranks every matching event.
