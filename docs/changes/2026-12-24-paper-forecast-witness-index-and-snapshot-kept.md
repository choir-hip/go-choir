---
date: 2026-12-24
title: forecast checks read an ordered index, and a write that never started keeps the world-machine snapshot
class: orange
---
What: `Standing: built`. `checkForecastIndexed` finds a forecast's witness by
binary search in per-entity source lists ordered by arrival and ID, instead of
testing every candidate source with a new map. `BeatLifecycles` reads every
beat's state from one newsroom index, and the ground-forecast sweep uses it. A
world-machine commit whose context has already ended, or that fails opening its
condition read (`objectgraph.ErrWriteNotStarted`), no longer drops the cached
snapshot. A conflict or an unknown outcome still drops it.

Why: these two reads held 70% of the live Paper's CPU, 327% of a core, and each
write that never started made every reader wait for a full reload. See
[the problem](../problems/paper-forecast-checks-burn-two-cores-and-a-failed-write-drops-the-snapshot-2026-12-24.md).

Proof: tests written first and seen failing on the old code
(`forecast_witness_index_test.go`, `TestSnapshotCacheF7`). The indexed check
matches the full scan `CheckForecast` over 2,400 generated forecasts. A local
benchmark of 40 forecasts joining 200 entities over 20,000 sources went from
3.7 s and 7.9 GB allocated to 10 ms and 6 MB. On the live
Paper no capture ingest job was lost in the two hours from 13:31Z on 2026-12-24
([CPU claim](../calibration/claims/20261224T0626Z-paper-cpu-after-forecast-witness-index.md),
[ingest claim](../calibration/claims/20261224T0626Z-paper-capture-ingest-stops-losing-jobs.md)).

Replaced: the per-candidate entity map, the per-beat index build, and dropping
the snapshot on every commit error.

Undo: revert the commit. No stored shape changes.
