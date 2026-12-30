---
id: 20261230T0008Z-k23-wal-maintenance-relief
recorded: 2026-12-30T00:08Z
who: agent
kind: experiment
p: 0.85
settle_by: 2026-12-31T00:08Z
evidence_source: uncached Go 1.26.10 -race test outputs in internal/store (wal_maintenance_test.go, wal_bound_test.go, open/close/reopen tests), internal/agentcore observability tests, and all repo gates
status: settled
settled: 2026-12-30T00:17Z
outcome: true
evidence: Go 1.26.10 uncached -race run passed all 8 WAL tests in 41.464s: TestWALBoundShrinksThePinnedWAL (15.17s), TestWALMaintenanceRelievesStarvationUnderConcurrentTraffic (3.20s: 76,281,832 -> 0 B reset / 70,072 B post-traffic, 8 writes + 44 reads, p50=2ms p95/max=297ms, exact row parity & quick_check=ok), TestWALMaintenanceWriterProgressDuringPassiveBackfill (3.23s: 86,964,992 -> 0 B, 50 concurrent writes on s.db during off-pool PASSIVE, max_write_lat=8ms), TestWALMaintenancePinnedReaderSkipsResetAndRecoversAfterRelease (3.53s: PinnedByReader=true, ResetAttempted=false, post-release 76,290,072 -> 0 B), TestWALMaintenanceBoundedFailureBackoffAndInterruption (2.85s), TestWALMaintenanceCloseReopenParityAndNoOverlappingWorkers (6.68s: 1 worker, 3 overlap skips, Close/Reopen parity across 140 rows), TestWALMaintenanceBusyResetRecordsBusySkipWithoutBlocking (2.47s: non-waiting busy_skips=1, 0 errors, post-release 76,281,832 -> 0 B in 30ms), TestWALMaintenanceCloseWhileCycleInFlight (1.98s). Existing TestReopen*/TestClose*, agentcore observability tests (4.942s), go vet, autoputer/corpusd builds, lockscope, test-hang-guards, and guest-floor-paths all passed.
brier: 0.0225
---
Adding a small separable independent WAL maintenance worker in internal/store
(targeting only existing origin/main paths: wal_maintenance.go, wal_bound.go,
store.go, open.go; no new switches, no lease or authority changes, no manual
WAL file deletion or truncation) that opens an on-demand independent SQLite
connection off s.db with PRAGMA busy_timeout=0, runs bounded PASSIVE backfill
rounds off the write pool, monitors writer frame progress, and attempts
non-waiting PRAGMA wal_checkpoint(TRUNCATE) only once caught up will:
(1) shrink a >64 MiB pinned WAL under continuous concurrent writers and short
    readers while writers continue committing during PASSIVE backfill with
    bounded latency and zero write-pool monopolization;
(2) skip reset without blocking when an active reader pins the WAL, apply
    bounded exponential backoff on errors, handle mid-cycle cancellation
    cleanly, preserve Close/Reopen parity and idempotency, and prevent
    overlapping workers or cycles;
(3) pass all uncached Go 1.26.10 -race tests and repo gates (including
    lockscope, test-hang-guards, guest-floor-paths, guest-security-epoch)
    with zero dependencies on non-main branch work.
Disposable local proof only; live Paper cause and live relief remain unproved
here.
