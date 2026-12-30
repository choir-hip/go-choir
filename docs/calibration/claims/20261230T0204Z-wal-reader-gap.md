---
id: 20261230T0204Z-wal-reader-gap
recorded: 2026-12-30T02:04Z
who: agent
kind: experiment
p: 0.74
settle_by: 2026-12-31T02:04Z
evidence_source: lane CI internal/store TestWALMaintenanceSnapshotGap
status: settled
settled: 2026-12-30T02:55Z
outcome: partial
evidence: Lane CI 52662660279 passed on 0524880667. The amended test establishes eventual worker reset including after Reopen and one retry under a continuing pin. It no longer establishes reset before reading. In docs/evidence/k23-wal-gap-0524-proof-2026-12-30 S1 the 250 ms wait expired in both disposable runs (312 and 443 ms cycles). The caller can proceed before completion. This lane prediction was recorded before CI but was not yet on main.
---

After a blocked timed backfill and release of the sole pin, the next filtered
snapshot will allow a worker reset before reading, including after Reopen.
A second snapshot under the same continuing pin will not retry again.
