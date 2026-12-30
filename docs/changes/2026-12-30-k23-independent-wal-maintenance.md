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

Proof: Local disposable `-race` proof on Go 1.26.10 (claims
`20261230T0008Z-k23-wal-maintenance-relief` and
`20261230T0040Z-k23-wal-maintenance-close-reopen-hardening`, both settled
`true`):
`TestWALMaintenanceNilGuards`,
`TestWALMaintenanceRelievesStarvationUnderConcurrentTraffic/ObservedShrinkUnderContinuousTraffic`
(`76,281,832 -> 67,108,864 B` under concurrent writes + 2 readers,
writer latency `p50=3ms p95/max=302ms`),
`TestWALMaintenanceRelievesStarvationUnderConcurrentTraffic/ProvenWorkerTruncateResetViaBackgroundLoop`
(`76,281,832 -> 0 B`, `resets=1 runs=1`),
`TestWALMaintenanceWriterProgressDuringPassiveBackfill` (`86,964,992 -> 0 B`,
`36` concurrent commits on `s.db` during off-pool `PASSIVE`, `max_write_lat=13ms`),
`TestWALMaintenancePinnedReaderSkipsResetAndRecoversAfterRelease`,
`TestWALMaintenanceBoundedFailureBackoffAndInterruption`,
`TestWALMaintenancePartialProgressCancellationAndConvergence`
(`round=1 ckpt=18515/22664` partial backfill + mid-cycle cancel -> converged
`0 B`, `resets=1`, `87/87` rows),
`TestWALMaintenanceCloseReopenParityAndNoOverlappingWorkers` (clears stale
`WALMaintenanceStats` on `Reopen`),
`TestWALMaintenanceFailedCloseTimeoutRestartsAfterDrainAndHandlesSubsequentClose`
(`RestartsAfterDrainWhileServing` and `SubsequentCloseCancelsPendingRestart`),
`TestWALMaintenanceBusyResetRecordsBusySkipWithoutBlocking` (`busy_skips=1`,
`0` errors, non-waiting), `TestWALMaintenanceCloseWhileCycleInFlight`,
`TestWALBoundShrinksThePinnedWAL`, `TestReopen*`/`TestClose*`, 3× `-race`
repeat of WM1/WM5/WM8, `lockscope` (`0` new), `check-test-hang-guards.sh`, and
`check-guest-floor-paths`. Live Paper relief and deployed proof remain open.

### Follow-up lifecycle & concurrency hardening over `4a3f2b0e15`

- **Failed `Close` timeout recovery & subsequent `Close` safety:** `Close()`
  delegates to `closeWithDeadline`, and on `stopWALMaintenance` timeout calls
  `startWALMaintenance()` before returning a worker-specific `ErrCloseLeftOpen`. If the
  canceled worker is still draining, `restartOnDrain` launches a replacement
  worker atomically under `walMaint.mu` before closing the old `done` channel;
  a subsequent `Close()` sets `stopping=true, restartOnDrain=false` so the
  draining worker exits without restarting and `stopWALMaintenance` drains to
  `activeWorkers == 0` without holding `walMaint.mu` across channel waits.
- **`Reopen` stale stats & nil guards:** `reopen` calls
  `resetWALMaintenanceStats()` before `startWALMaintenance()`; `relieveWALOnce`
  and `walFileBytes` guard `s == nil` (and default `ctx == nil`) before
  dereferencing fields.
- **Zero package-global mutable state or hook races:** Converted tuning
  defaults to immutable `const` values and moved test overrides/hooks into
  per-store `walMaintenanceConfig` with a buffered-1 `wake` channel under
  `walMaint.mu`. Left `defaultOpenWALMaintenanceDB` (DSN) and SQLite checkpoint
  frame-validation blocks untouched for clean cherry-pick alongside separate
  DSN/frame fixes.

Replaced: Nothing; augments existing `wal_bound.go` (`CheckpointAfterLongRead`
and `SQLiteJournalSizeLimit`) without altering production writers or leases.

Undo: Revert this commit (`git revert <sha>`).

The isolated maintenance connection now opens existing files only, sets
zero busy timeout from connection setup and leaves journal mode unchanged.
The regression initially observed file creation, 30000 ms and WAL conversion.
Invalid frame counts cannot establish catch-up or a successful reset.

### WAL size drill

On the Mac, 160 inserts of 64 MiB zero blobs behind one reader produced
10,813,768,152 WAL bytes. With that reader released and no more writes,
one maintenance cycle reset the WAL to zero in 20.398 seconds on 0165e0900.
All 160 rows, their total length and quick_check passed. This measures
a disposable database with zero-filled payloads and idle writers. It
does not predict guest latency, overlapping-reader behavior or host reclaim.
Allow disk space for both a 10 GiB WAL and its database. Run from repo root.

```sh
overlay=$(mktemp)
trap 'rm -f "$overlay"' EXIT
printf '{"Replace":{"%s/internal/store/wal_size_drill_test.go":"%s/docs/evidence/k23-wal-size-drill.go.txt"}}' "$PWD" "$PWD" >"$overlay"
go test -overlay="$overlay" -timeout=18m -count=1 -v -run '^TestPaperSizeWALDrill$' ./internal/store
```

The default close budget again begins after serialization, telemetry
drain and detached-work interruption. A maintenance timeout retains
ErrCloseLeftOpen and identifies the worker. The counters distinguish
incomplete backfill from a busy reset without guessing the lock holder.
The size drill also passed on 3bcc321 in 24.124 seconds for the cycle,
with the same before and after bytes and parity checks.

The public Close regression test uses virtual time to consume ten seconds
during lease shutdown and almost ten more waiting for worker drain. Moving
the deadline back to Close entry failed that control. Shutdown suppresses
only cancellation errors, preserving independent failures. An incomplete
backfill after a busy reset retry has one final disposition.

### Retry between filtered graph transactions

Orange. At 02:06 UTC on 5b6fc026175a, 20 consecutive incomplete
backfills accompanied a rise to 895,786,912 WAL bytes. A timer alone can
miss the interval between adjacent transactions. On the store's graph read
pool, the next full snapshot can now offer the single maintenance worker
one retry after an incomplete periodic pass. It holds the snapshot slot
before borrowing a connection. The caller stops waiting on cancellation or
worker exit. A newer completed cycle invalidates the request. The worker
checks the same file-size threshold, honors error backoff and marks the
cycle with snapshot_gap. A failed gap retry cannot arm another retry.
Reopen binds the adopted reader to the current store.

The initial disposable TestWALMaintenanceSnapshotGap failed with one
incomplete run and no retry. With the handoff, the race test passed three
times including a continuing pin and a reopened database. These fixtures
cannot establish the live holder or the cost of delaying a scope load.
Watch scope deadlines, publication, incomplete runs, resets and guest WAL
bytes after rollout. Revert the retry commit to restore timer-only behavior.

### Bound handoff time and distinguish attempts from resets

The reader now waits for at most a 250 ms timer, skips a short caller
deadline and shares the remaining interval with a replacement after
cancellation. Only a periodic incomplete backfill or busy reset without
an error arms one offer. A new worker clears that state. On initial
PASSIVE contention the gap cycle yields once for the usual round pause.
Other readers and writers continue throughout. A checkpoint can outlast
the reader wait and fail to reset. The counters under wal.maintenance
distinguish gap_offers, gap_runs, gap_resets, cumulative gap_wait_ms
and gap_wait_timeouts. A timed pass can supersede a queued offer.

The short deadline and busy reset controls failed before their fixes.
Three local race runs passed after the fixes. A 269 ms checkpoint
completed beyond the reader budget. The revised drill waits separately
for the worker's outcome. This supersedes the expectation that every
worker reset will precede the next read. Live durability remains open.
Revert the handoff changes together to restore periodic checks only.
