---
date: 2026-12-22
title: Paper disk relief: 7-day run-memory carry and processed actor content blanking
class: red
---
What: `runMemoryCarryMaxAge` goes from 30 days to 7. Completed document-agent
runs that finished 7 days ago or longer are now retired by the existing
named-run `RunMemoryRetire` tape op; runs inside 7 days and inbox cursor rows
stay, passivated runs stay at any age, and an older run that stays still pins
the newer runs of its agent. Each retirement wake (about 10 minutes after boot,
then daily, under `store.telemetry_retire`) also blanks `content` on
`actor_updates` rows processed more than 7 days ago, 500 rows a batch with
250 ms between batches. No row is deleted: `update_id` still deduplicates and
redrive families keep their size. The actor log is a local file that is not on
the tape, so blanked content cannot be recovered from `state-actor.db`; the
tape still holds the original records.

Why: [Paper VM disk at 87.73%](../problems/paper-disk-growth-and-broken-wm-feedback-loops-2026-12-22.md):
1,239,991 of 2,153,036 `run_memory_entries` rows were held only as carry
sources aged 7 to 30 days, and processed actor content was never pruned.

Proof: failure-first tests in `internal/store/run_memory_retire_7d_test.go`
(8 to 29 day runs retired, the rest untouched, replay equal to live, the wake
runs the pruner) and `internal/actor/log_sqlite_prune_test.go` (dedup and
redrive counts unchanged, unprocessed and recent content kept, batch bound,
idempotent), under `-race`. Not proved on staging or the live Paper VM. The
2.5 GiB estimate is not measured, and runs pinned by an older passivated run
are not released. The actor log has no `auto_vacuum`, so blanking there lets
SQLite reuse pages and does not shrink that file.

Replaced: the 30-day carry age, and processed actor content kept for good.

Undo: revert the commit. That stops further retirement and blanking; run
memory already retired is on the tape but is not restored by the revert, and
blanked actor content is not restored.
