---
id: 20261230T0204Z-wal-reader-gap
recorded: 2026-12-30T02:04Z
who: agent
kind: experiment
p: 0.74
settle_by: 2026-12-31T02:04Z
evidence_source: lane CI internal/store TestWALMaintenanceSnapshotGap
status: open
---

After a blocked timed backfill and release of the sole pin, the next filtered
snapshot will allow a worker reset before reading, including after Reopen.
A second snapshot under the same continuing pin will not retry again.
