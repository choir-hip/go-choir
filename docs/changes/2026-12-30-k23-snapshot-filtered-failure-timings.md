---
date: 2026-12-30
title: Failure-only aggregate timings on ReadObjectSnapshotFiltered
class: orange
---
Standing: built | kind: happened | settled-by: local Go 1.26.10 -race suite on internal/objectgraph; live Paper 90s timeout attribution requires deploy

What: Added privacy-safe, failure-only aggregate timing attribution to
`SQLStore.ReadObjectSnapshotFiltered` (`internal/objectgraph/snapshot_timing.go`,
`internal/objectgraph/sql_store.go`, `internal/objectgraph/snapshot_timing_test.go`)
on a clean branch from `5b6fc02617`. On failure (from `acquireSnapshotSlot`
onward), emits one structured log line reporting `phase` (`slot`, `begin_tx`,
`header_query`, `header_iter`, `body_fetch`, `commit`), safe `err_kind`
(`deadline_exceeded`, `canceled`, `missing_body`, `sql_error`), `total`,
`slot_wait`, `begin_tx`, `header_query`, `header_iter`, `headers_scanned`,
`headers_kept`, `headers_tombstone`, `body_fetch`, `body_batches`,
`bodies_fetched`, `body_bytes`, `commit`, `kinds_count`, static registered
`kinds` summary (`unregistered` for unknown kinds), and `filtered`. Zero
normal-path logging, zero SQL text, zero sensitive inputs (`owner_id`,
`computer_id`, `canonical_id`, `metadata`, `body`), and zero changes to locks,
retention, timeouts, or SQL queries.

Why: Live Paper on `5b6fc02617` continued hitting 90s timeouts in
`ReadObjectSnapshotFiltered` across both header and body phases alongside 6
consecutive partial `PASSIVE` WAL checkpoints advancing around each 90s
window. Separating `slot_wait`, `begin_tx`, `header_query` (temp B-tree sort),
`header_iter`, header/tombstone counts, and `body_fetch` batch progress on
failure helps locate time spent before a timeout. Successful reads still
pay for clock reads and counters. They emit no timing log. The driver can
defer work from the initial header query to row iteration. Read those two
durations together when assessing the cost of sorting. Millisecond rounding
and unmeasured work mean the phase times need not sum to the total.

Proof: Local uncached Go 1.26.10 `-race` proof (claim
`20261230T0205Z-k23-snapshot-filtered-failure-timings`, settled `true`): full
`./internal/objectgraph` suite (`150.870s`), `TestReadObjectSnapshotFilteredFailureTimings`
(`ST1`–`ST7`, `2.96s`), `go vet ./internal/objectgraph ./internal/worldmachine ./internal/store`,
`lockscope` (`0 new`), `check-test-hang-guards.sh`, and `check-guest-floor-paths`.
Live Paper attribution remains unproved until deployed.

Replaced: Nothing; instruments existing `ReadObjectSnapshotFiltered` and
`attachBodies` without changing queries, locks, retention, or timeouts.

Undo: Revert this commit (`git revert <sha>`).

In the combined build, snapshot_gap measures the optional worker handoff
after acquiring the graph slot. Cancellation there precedes BeginTx and
has its own phase. Kind summaries are constructed only on failure. The
worker still owns checkpoint work and its lifecycle. No change to the
header query or to the graph read deadline is included.

Combined verification on 896999d9a71d6ab314c2936537e010e016eec0e7
ran uncached on the Mac. The full objectgraph race suite passed in
189.213 seconds including TestSnapshotGapTiming. The store race selection
TestWALMaintenance|TestWALBound|TestReopen|TestClose passed in 44.940
seconds. This supplements the earlier component claim. The phase shows
where cancellation was observed. A near-zero snapshot_gap does not establish
a wait, and a concurrent deadline can mask a more specific error in the
aggregate classification. Underlying errors still reach the caller.

```sh
go test -count=1 -race ./internal/objectgraph
go test -race -count=1 -run 'TestWALMaintenance|TestWALBound|TestReopen|TestClose' ./internal/store
```
