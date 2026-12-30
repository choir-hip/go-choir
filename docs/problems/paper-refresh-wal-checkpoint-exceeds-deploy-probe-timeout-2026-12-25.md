---
date: 2026-12-25
standing: active
problem: A planned Paper VM refresh killed the old Firecracker process without a prior WAL checkpoint, leaving the new boot to flush a >6.6 GB SQLite WAL inside the first replayed event's finalize step (12m40s), while vmctl kept ownerships.json on the old VM URL until RefreshVM returned so the CI deploy probe timed out at 10m against a stale address.
---
# Paper refresh WAL checkpoint exceeds deploy probe timeout

## Problem

During the Slot 3 staging deploy of `3cd58e6ef0a0e500eb1cda419c650ecce3110373`
(GitHub Actions run `51823011084`, attempt 1), `Deploy to Staging (Node B)`
failed at `2026-12-25T18:02:53Z` after the `600s` `curl` timeout against
`/internal/vmctl/deploy-refresh`. Paper was neither OOMing nor regressing:
Firecracker PID `2976949` (`epoch 14041`, `3cd58e6ef`) was already running on
`10.200.159.2:8085` with low memory use (`191 MB` RSS, `hwm 688 MB`,
`MemAvailable 7.50 GB`), returning `503 {"status":"replaying"}` while flushing
a multi-gigabyte SQLite WAL inside `finalizeBatch -> _walCheckpoint`.

Because `vmctl` updates `own.ComputerURL` and writes `ownerships.json` only
after `mgr.RefreshVM` returns, deploy diagnostics still saw the stale
`10.200.158.2:8085` address from `epoch 14040`.

## Evidence

- **Console log (`vm-state/vm-1669020adcece51c2f5ff9b6df399ef5/console.log`, `epoch 14041`):**
  - `17:53:11Z`: `startup phase=runtime-store-open status=complete duration=58ms`
  - `18:05:58Z`: `computer event appender: replay apply slow seq=18800462 elapsed=12m40.388903885s`
  - `18:06:10Z`: `computer event appender: replay applied 1 events through seq=18800462 in 12m51.957s (0 events/s; fetch 171ms in 1 pages, payload prefetch 0s, apply 12m40.389s: reduce 0s, verify 0s, prepare 1ms, finalize 12m40.388s of which payload fetch 9ms; commit 0s)`
  - `18:09:39Z`: `autoputer: computer event authority reconstructed (replay complete)` (`16m28s` after `runtime-store-open`).
- **Live host measurements during the stall (`18:02Z`–`18:08Z`):** `epoch 14041`
  read `~29 GB` and wrote `>6.66 GB` at `~47 MB/s` to `data.img` (`128 GiB`)
  while `autoputer` held `191 MB` RSS (`Cached 7.31 GB`, `MemAvailable 7.50 GB`).
  Once the checkpoint finished, `10.200.159.2:8085/health` returned HTTP `200`
  `status=ready` (`commit=3cd58e6ef0a0e500eb1cda419c650ecce3110373`),
  `ownerships.json` updated to `10.200.159.2`, and `gh run rerun 51823011084 --failed`
  succeeded in `5m23s`.
- **Code paths verified on `3cd58e6ef`:**
  - `internal/vmmanager/manager.go:2048-2065` (`RefreshVMWithConfig`): calls
    `m.killFirecrackerProcess(inst, "refresh")` with no pre-stop WAL checkpoint.
  - `internal/vmctl/ownership.go:3844-3962` (`refreshVMForDesktop`): updates
    `own.ComputerURL = info.HostURL` and calls `r.saveLocked()` only after
    `mgr.RefreshVM` returns.
  - `.github/scripts/node-b-ci-deploy:777`: caps the `deploy-refresh` HTTP call
    at `timeout 600`.
  - `internal/store/wal_bound.go:85-128`: `CheckpointAfterLongRead` runs only
    after snapshot capture (`internal/agentcore/snapshot_producer.go:917`),
    compact copy (`internal/store/compact.go:307`), and capsule store copy
    (`internal/store/snapshot_to.go:111`). Neither `StartTelemetryRetirement`
    nor `textureSourceSetRetirePlan` calls it after scanning hundreds of
    thousands of rows.
  - `internal/dbx/dbx.go:75`: `SQLiteJournalSizeLimit` is `64 MiB`, which
    truncates only on the first commit after a WAL restart — it cannot bound
    a WAL pinned by a long-running reader.

## Belief

Long-running read transactions inside `epoch 14040` (including
`textureSourceSetRetirePlan` / `LoadRows` scanning `725k+` `source_ref` rows
while background writes and incremental vacuums continued) pinned SQLite's
WAL read-mark and prevented `PASSIVE` checkpoints from advancing. Killing the
Firecracker process during refresh left `>6.6 GB` of uncheckpointed frames in
`state.db-wal`. On boot of `epoch 14041`, the very first replayed event
(`seq=18800462`) triggered `sqlite3WalDefaultHook` / `_walCheckpoint` inside
`finalizeBatch`, blocking `/health` in `replaying` for `12m40s`, longer than
the deploy script's `600s` wait.

## Remaining error

- We did not inspect `state.db-wal` bytes on `epoch 14040` before the kill or
  inside `epoch 14041`'s guest filesystem after boot (`/health` reports
  `"wal": null`), so the exact pre-kill WAL frame count and which reader
  pinned it longest are inferred from `~29 GB` read / `>6.66 GB` written during
  `finalize 12m40.388s`.
- It is also not yet measured whether Wave P4a (`texture-retire-stream-rows`)
  alone eliminates the pinned WAL read-mark or whether `StartTelemetryRetirement`
  / `textureSourceSetRetirePlan` still needs explicit
  `CheckpointAfterLongRead` calls plus a graceful checkpoint on planned refresh.

## Candidate fixes

1. Call `CheckpointAfterLongRead` after retirement passes finish (and between
   bounded batches) once Wave P4a shortens `LoadRows` read lifetimes.
2. Perform a bounded `PRAGMA wal_checkpoint(PASSIVE)` (or `TRUNCATE` after
   draining writers) during planned guest refresh before killing Firecracker.
3. Expose the in-flight refresh VM URL in `vmctl` diagnostics (and align the
   deploy probe with `replaying` status) so a long replay is reported clearly
   instead of probing the dead VM's IP.

## Running Paper, 2026-12-29 23:53 UTC

A bounded guest data_volume=detail walk completed in 732 ms without
truncation. The main file occupied 96,672,661,504 allocated bytes and
state.db-wal occupied 9,792,073,728 allocated bytes (9,792,065,832
apparent). Guest available space was 16,595,324,928 bytes. The log
therefore consumes real guest space. Its length grew by 72,483,160 bytes
since 23:50:02. This does not measure unique host image blocks.
See [the header readings](paper-disk-growth-and-broken-wm-feedback-loops-2026-12-22.md#live-sqlite-header-and-log-2026-12-29-utc).

Two goroutine samples with one active read connection each caught
SnapshotCache.runLoad → loadSnapshot → LoadScope →
ReadObjectSnapshotFiltered, one in attachBodies. This is the World
Machine graph reader, distinct from the snapshot capture producer.
The former takes one read transaction through headers and body reads.
The producer reported no capture in flight in the preceding status sample.
The graph load has a 90 s timeout. Neither sample proves a continuous
pin. The zero checkpoint counter covers only explicit CheckpointAfterLongRead
calls. A chain of overlapping short readers may also prevent WAL reset.

Test on disposable writer and reader pools. Compare backfilled frames,
file length after the next commit, and allocated bytes with one reader,
overlapping readers, and a gap after release. Require writer progress and
surviving data after reopen. Do not assume that PASSIVE alone shrinks
the log or that another deploy will safely clear it.

## World Machine scope deadlines, December 30 UTC

At 00:10, staging and Paper be11389edeeb were ready, disk 87.9% used,
WAL 10,081,499,952 bytes, available 16,294,043,648 bytes. Filtering
the health probe's five retained console files by the literal
`load worldmachine scope:` gave 574 deadline lines in 19,057 lines,
188 distinct timestamp seconds from Dec 29 19:30:35 to Dec 30 00:11:07.
The last four groups were at 00:06:37, 00:08:07, 00:09:37 and 00:11:07.
There were 467 scan-body, 44 fetch-bodies and 12 iterate-bodies errors,
27 header errors and 24 other errors. Waiters can share a single error.
These are log counts, not independent loads or time spent per phase.

The shared load lasts at most 90 seconds. On timeout the cache drops
the failed entry and the next request starts over. During each read,
headers in canonical order cause 256-key body batches to revisit distant
integer primary key ranges inside one SQLite snapshot. Try grouping by
rowid while restoring each body's original header position. Check a
scrambled order spanning multiple batches, NULL vs missing rows, cancelled
contexts and the indexed plan. Compare before and after on the same
disposable data. A repeated scan is a plausible WAL reader, but neither
the traces nor a synthetic test establish the cause of live disk growth.

### Lookup review, December 30

The pre-cancel fast path in 883507e267 drops the fetch-bodies label used
to classify the trace. Preserve it along with errors.Is. A rowid seek
check alone also cannot exclude a temporary sorter. Require no temporary
B-tree for singleton, partial and full fetches. Pin an actual read before
a separate writer reuses a key, then verify the old body in a later batch.

### Independent maintenance connection, Dec 30

The candidate inherits the ordinary writer DSN. A maintenance probe could
create an absent database, wait on open with a 30 second busy timeout or
convert a replacement database to WAL. SQLite also returns negative frame
counts outside WAL mode. Test these paths before accepting any reset claim.
An existing-file connection with no journal-mode assignment should avoid
these effects. This does not establish the cause of Paper's long reads.

### Shutdown ordering, Dec 30

Review of 3bcc321 found that the test deadline seam moved production
deadline creation ahead of close serialization and telemetry drain. This
could leave no time to join even an idle worker. Preserve the original
budget start, test the default budget and distinguish worker timeout from
a live statement on the write connection. A stalled checkpoint alone
cannot identify which reader or writer caused the stall.

## December 30 staging refresh on 5b6fc02617

At 01:31 UTC on be11389edeeb, the guest reported 11,687,109,272 WAL
bytes, zero explicit long-read checkpoints and 14,641,164,288 bytes
available. Disk usage reached 89.3% before refresh. The health gate
reported P0 at 01:44 during the planned refresh. Both health and process
memory probes timed out. The boot console placed the first
store-header-body-split phase at 01:44:24 through 01:47:05 (160.324 s)
and runtime-store-open at 79 ms. Firecracker reads and writes advanced,
with no console OOM or panic. A second boot at 01:47:45 took 24 ms in
the split phase and 76 ms in store open.

At 01:48:28 both deployment and guest reported 5b6fc026175a, HTTP 200,
80.4% used and a health alert awaiting refresh. Observability then showed
181,312 WAL bytes and 26,451,574,784 available, a gain of 11,810,410,496
bytes from the 01:31 sample. No manual WAL manipulation or data retirement.
The first layout probe opens and closes SQLite before runStoreSplitUnderGate
binds its listener. Recovery on that path is plausible. These observations
do not identify which checkpoint returned space, establish the cause of
the second boot, prove maintenance under sustained readers, or measure host
image discard. The service deployment step in Actions 52654488571 passed.

The health alert cleared by 01:51 UTC. At 01:55:41 UTC, eight minutes
into the second boot, scripts/check-live-paper-health passed on
5b6fc026175a with 51 routing progress lines, 11 intake polls, 80.5%
used and zero alerts. The guest had 26,270,461,952 bytes available
(+11,629,297,664 since 01:31), a 67,108,864 byte WAL and no reported
maintenance cycle. The newest front article still predated the restart.
Scope loads timed out on snapshot headers at 01:53:35 and 01:55:05.
The ordering change only affects the body phase. Keep the timeout and
sustained WAL behavior open separately from the confirmed space recovery.
