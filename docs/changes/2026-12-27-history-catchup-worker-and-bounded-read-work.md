---
date: 2026-12-27
title: Async history catch-up worker, durable verified cursor and bounded read work
class: orange
---
What: Removed the synchronous external history lookup from the canonical guest
projection path and the startup backfill before `rt.Start`. `store.FinalizeBatch`
/ `FinalizeReplayBatch` now only notify a non-blocking `ProjectionHistoryNotifier`
after commit (coalesced wake); one lifecycle-managed
`historyread.CatchUpWorker` owns catalog advancement from the durable verified
cursor through the exact projection head, with `Start` returning immediately,
`Close` cancelling and joining it, an initial drain for missed wakes and a head
re-check loop for commits during paused fetches. Autoputer builds this worker
during runtime construction and starts it asynchronously after replay; it never
waits on catch-up before `rt.Start`. `historycatalog` adds a durable verified
cursor updated atomically with each step, SQLite mutation-invalidation triggers
on tape steps and entries, full-prefix validation on `Open`/rebuild, and
indexed primary-key checks for `LastTapeStep`, `TapeCoverageStatus` and
`CoverageStatus` instead of per-read prefix scans. `historyread` deduplicates
same-handle host fetches within each page and holds at most one verified record
at a time before restoring page order. `historyarchive`/platform bound retained
host locators to 128 per computer and 256 LRU computer slots, re-resolving
evicted handles from the canonical append receipt and tape; cross-computer slot
isolation from `fec2ce985f` is retained. Runtime archive use now requires a
positive sequence and valid SHA-256 exact head, keeps fallback to the complete
hot store only for `ErrIncomplete`, and leaves corruption, gap, replacement and
stale-head refusals visible.
Why: The previous integration performed external HTTP after every canonical
commit, blocked runtime startup on backfill, scanned the whole verified step
prefix on ordinary reads, re-fetched one opaque handle per entry in multi-op
batches, and retained every lazily resolved host locator. Under a paused fetch
or long history this amplified storage work and reduced availability.
Proof: Local `GOTOOLCHAIN=go1.26.10 GOFLAGS=-mod=mod go test ./internal/historycatalog ./internal/historyarchive ./internal/historyread ./internal/agentcore ./internal/store -run ...` and `go test -race ./internal/autoputer -run 'TestRuntimeHistoryArchive|TestHistoryCatchUp'` pass on the working branch; new real autoputer e2e tests cover paused fetch versus committed writes and runtime readiness, interrupted catch-up and restart from the durable cursor, catalog mutation visible corruption refusal, same-handle page dedup, and catalog tests cover indexed query plans, open/reopen mutation validation and bounded host indexes. Not deployed, not activated live, no live Paper data read, no production latency/backlog claim.
Replaced: Replaces the post-commit synchronous recorder call, the pre-`rt.Start`
backfill in `autoputer/run.go`, per-read prefix scans in the guest catalog, and
per-entry host lookup loops in `historyread`; `SetProjectionHistoryRecorder`
remains as a non-blocking compatibility adapter while production installs the
worker notifier. No feature switch was added.
Undo: Revert the commits on this working branch; they are additive to the
storage redesign branch and not deployed.

Review reproduced a second attempt before the first retry deadline when a
write arrived during a transient outage. Notifications now stay coalesced
until the timer expires. Shutdown publishes completion after clearing worker
state so an immediate restart sees an idle worker. The virtual-clock test
failed before the fix and passed across three retry intervals afterward.
Local race runs passed for historyread, historycatalog, historyarchive and
the seven RuntimeHistoryArchive/HistoryCatchUp integration tests. Revert
this correction to restore wake-interruptible retries. No live proof.
