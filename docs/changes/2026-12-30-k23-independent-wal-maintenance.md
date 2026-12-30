---
date: 2026-12-30
title: Independent off-pool WAL reset-starvation maintenance worker
class: orange
---
Standing: built | kind: happened | settled-by: local Go 1.26.10 -race tests in internal/store/wal_maintenance_test.go; live Paper cause and live deployment remain unproved

What: Adds a small separable background WAL maintenance worker in
`internal/store/wal_maintenance.go`, surfaced via `WALStats.Maintenance`
(`internal/store/wal_bound.go`) and wired cleanly into `Store` lifecycle
(`internal/store/store.go`, `internal/store/open.go`: `Open`, `Reopen`,
`Close`) with zero new switches, zero lease or authority changes, and zero
dependencies outside `origin/main`. When `state.db-wal` stays at or below
`128 MiB` (`2 × dbx.SQLiteJournalSizeLimit`), the worker opens zero extra
SQLite connections. When `state.db-wal` exceeds `128 MiB`, one non-overlapping
cycle opens an on-demand independent SQLite connection off `s.db` with
`PRAGMA busy_timeout = 0` and `PRAGMA wal_autocheckpoint = 0` (always closed
via `defer`), runs bounded `PASSIVE` backfill rounds off the write pool while
monitoring writer frame progress (`WriterFramesDelta`), stops immediately
without attempting reset if an active reader pins an older read mark, and
attempts non-waiting (`busy_timeout = 0`) `PRAGMA wal_checkpoint(TRUNCATE)`
only once caught up (`<= 256` uncheckpointed frames). Consecutive errors apply
capped exponential backoff (`30 s` to `10 m`). Never manually edits, truncates,
or deletes `-wal` files.

Why: Live Paper `state.db-wal` grew past `10 GB` (`10,011,023,232 B`, `87.9%`
disk used) with `64 MiB` `journal_size_limit` and `0` explicit checkpoints.
Under concurrent readers and writers, running `PASSIVE` on `s.db`
(`MaxOpenConns=1`) would monopolize the single write connection across a
multi-minute backfill, while `PASSIVE` alone cannot reset the WAL if readers
overlap or open during backfill. Running `PASSIVE` backfill off `s.db` and
only attempting non-waiting `TRUNCATE` once caught up relieves WAL reset
starvation without blocking writers or adding opt-in switches. This candidate
does not claim the root cause of live Paper's active reader is established.

Proof: Local disposable `-race` proof on Go 1.26.10 (claim
`20261230T0008Z-k23-wal-maintenance-relief`, settled `true`):
`TestWALMaintenanceRelievesStarvationUnderConcurrentTraffic` (`76,281,832 -> 0 B`
reset / `70,072 B` post-traffic under concurrent writes + 2 reader goroutines,
writer latency `p50=2ms p95/max=297ms`),
`TestWALMaintenanceWriterProgressDuringPassiveBackfill` (`86,964,992 -> 0 B`,
`50` concurrent commits on `s.db` during off-pool `PASSIVE`, `max_write_lat=8ms`),
`TestWALMaintenancePinnedReaderSkipsResetAndRecoversAfterRelease`,
`TestWALMaintenanceBoundedFailureBackoffAndInterruption`,
`TestWALMaintenanceCloseReopenParityAndNoOverlappingWorkers`,
`TestWALMaintenanceBusyResetRecordsBusySkipWithoutBlocking` (`busy_skips=1`,
`0` errors, non-waiting), `TestWALMaintenanceCloseWhileCycleInFlight`,
`TestWALBoundShrinksThePinnedWAL`, `TestReopen*`/`TestClose*`, `agentcore`
observability tests, `lockscope`, `check-test-hang-guards.sh`, and
`check-guest-floor-paths`. Live Paper relief and deployed proof remain open.

Replaced: Nothing; augments existing `wal_bound.go` (`CheckpointAfterLongRead`
and `SQLiteJournalSizeLimit`) without altering production writers or leases.

Undo: Revert this commit (`git revert <sha>`).

The isolated maintenance connection now opens existing files only, sets
zero busy timeout from connection setup and leaves journal mode unchanged.
The regression initially observed file creation, 30000 ms and WAL conversion.
Invalid frame counts cannot establish catch-up or a successful reset.
