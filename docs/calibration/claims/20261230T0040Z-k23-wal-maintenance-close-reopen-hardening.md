---
id: 20261230T0040Z-k23-wal-maintenance-close-reopen-hardening
recorded: 2026-12-30T00:40Z
who: agent
kind: experiment
p: 0.90
settle_by: 2026-12-31T00:40Z
evidence_source: uncached Go 1.26.10 -race runs of internal/store WAL maintenance and lifecycle tests plus repo gates and merge-tree cherry-pick check over 4a3f2b0e15
status: settled
settled: 2026-12-30T00:46Z
outcome: true
evidence: Uncached Go 1.26.10 -race runs passed across all tests: TestWALMaintenance|TestWALBound (41.472s: NilGuards 0.29s; WM1a ObservedShrinkUnderContinuousTraffic 76,281,832->67,108,864 B p50=3ms max=302ms; WM1b ProvenWorkerTruncateResetViaBackgroundLoop 76,281,832->0 B resets=1 runs=1; WM2 86,964,992->0 B writes_during=36 max_write_lat=13ms; WM5 PartialProgressCancellationAndConvergence round=1 ckpt=18515/22664 cancel -> converged wal=0 B resets=1 87/87 rows; WM6/WM7 Reopen cleared stale Maintenance stats to nil 140/140 rows; WM8 FailedCloseTimeout RestartsAfterDrainWhileServing 1.95s & SubsequentCloseCancelsPendingRestart 1.79s; BusyReset 239ms busy_skips=1; CloseWhileCycleInFlight 1.72s), 3x -race repeat of WM1/WM5/WM8 (29.471s), TestReopen|TestClose (13.717s), go vet, go build, lockscope (0 new), check-test-hang-guards, and check-guest-floor-paths. defaultOpenWALMaintenanceDB and checkpoint frame-validation blocks untouched.
brier: 0.01
---
Building a separable follow-up commit over 4a3f2b0e15 (without touching
defaultOpenWALMaintenanceDB or SQLite checkpoint frame-validation lines, and
with zero dependencies outside 4a3f2b0e15) will pass uncached Go 1.26.10 -race
tests and all repo gates while proving:
1. Failed Close timeout on a draining WAL maintenance worker reliably restarts
   a replacement worker once the canceled worker finishes draining while the
   store keeps serving (relieving the WAL and closing cleanly afterward), AND
   a subsequent Close arriving while the canceled worker is still draining
   cancels the pending restart and exits cleanly with 0 active workers.
2. Reopen clears stale WALMaintenanceStats from the prior database before
   starting maintenance on the adopted store.
3. Nil *Store receivers and nil contexts passed to WAL maintenance and
   walFileBytes return safely without panicking.
4. Injected partial PASSIVE progress (via a real mid-WAL read mark) followed by
   mid-cycle cancellation leaves the database intact without attempting reset,
   and a subsequent cycle after reader release converges cleanly to 0 B WAL
   with ConsecutiveFailures reset to 0.
5. WM1 explicitly separates observed WAL relief under continuous concurrent
   traffic from a race-free, deterministic proof that the automatic background
   maintenance loop itself executes Stage 2 TRUNCATE (Resets == 1, WALAfter == 0).
6. Removing all mutable package-global config variables and test hooks in favor
   of immutable default constants and per-store walMaintenanceConfig passes
   under -race with repeated runs (-count=3) and zero lockscope findings.
Local disposable proof only; live Paper relief remains unproved until deployed.
