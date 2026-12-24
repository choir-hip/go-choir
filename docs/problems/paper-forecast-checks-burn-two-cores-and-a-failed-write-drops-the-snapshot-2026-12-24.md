# The Paper spends two cores on forecast checks, and a write that never started drops the shared snapshot

Date: 2026-12-24. State: fix built, not deployed.

## Evidence

A 60 s CPU profile of the live Paper at 06:17Z (build `ad43f91a9`) held 196 s of
samples, 327% of a core on a 4-vCPU guest.

- 50% was `worldmachine.hasIntersection`, reached from each Texture frame:
  `worldMachineFrameContext`, `StoryRelatedAndPredictions`,
  `neighborhoodFiltered`, `checkForecastIndexed`. It built a map of the
  forecast's joined entities for every candidate source. The candidates come
  from an index keyed by those same entities, so the answer was always yes.
- 20% was `buildNewsroomIndex`, reached from `newsroomGroundForecastDesks`,
  which called `BeatLifecycle` for each beat. Every call builds the whole index
  and reads one field.
- Garbage collection was a large part of both.

The console from 02:25Z to 06:18Z held 98 `begin condition tx: context deadline
exceeded` lines, 39 `capture ingest job failed` and 145 `capture ingest queue
full`. A goroutine dump showed Texture frames, the capture trust budget and the
citation writer all waiting in `SnapshotCache.GetOrLoad`.

## Belief

`Store.commitConditional` dropped the cached snapshot on any error. An ingest
job that used its 60 s waiting for a snapshot then tried to commit on an ended
context. Nothing was written, but the snapshot was dropped, so the next job
waited for a full reload (27 s when measured on 2026-12-22) on a guest already
short of CPU, and ran out of time the same way.

## Remaining error

The share of reloads caused by this path is inferred from the log lines and the
code; no line names the reason for a reload. A conflict or an append with an
unknown outcome still drops the snapshot, on purpose.
