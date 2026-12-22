# The Paper VM's /health stalls on the write connection and on two full scans (2026-12-22)

Status: fix written with this record; not landed, not proved on staging.

## Problem

The Paper VM's `/health` answers `503 status=store_stalled`, or times out,
every few minutes.

## Clustering assessment (third round)

Three changes aimed at the same symptom landed and it returned each time:

| Commit | What it removed | What remained |
| --- | --- | --- |
| `015cc0a6c` | rescans in emergent-beat promotion; read pool raised to 12 | stalls |
| `b427430de` | full `choir.run` scans and story-index rebuilds | stalls |
| `a8a9dd8f1` | world-model scope load cancellation and cache drops | stalls |

Each round removed load from the read side. After the third, the read side
was idle and `/health` still failed, so read load was never the whole cause.
The frame changes from "which reader is slow" to "why does a health probe
touch the writer at all".

## Evidence

Live Node B at `a8a9dd8f1`, 2026-12-22 06:20 to 06:50Z, as reported to this
change from the `store_stalled` holder log (the traces were not re-read by the
author of the fix):

- `read_pool{max_open=12, idle=11}`, waits 0 ms; world-model load timeouts 0.
- `write_pool{max_open=1, wait_count=5777, wait_ms=388502}`.
- `unanswered=desk_pending_mutations,selfdev_active_operations,effective_release`,
  every 3 to 6 minutes.
- Holders in 29 minutes: `actor.(*SQLiteLog).RedriveFamilyStatus` 25, more
  than every other function together; `CountPendingAgentMutations` 17.
- 12 stacks in connection teardown (`sqlite3SchemaClear`,
  `pcache1TruncateUnsafe`, `sqlite3VtabUnlockList`, `sqlite3DeleteTrigger`).

Read from the code and from query plans by the author:

- `Store.Head`, `Store.CountPendingAgentMutations` and
  `selfdev.Store.ListByStates` all queried the write handle.
- With the write connection held by a transaction, all three miss a 100 ms
  deadline (`internal/store/health_reads_test.go`, red before the change).
- The pending count's plan was
  `SEARCH ... USING COVERING INDEX idx_texture_mutations_scope (owner_id=? AND computer_id=?)`:
  `doc_id` sits before `state`, so it walks every completed mutation of the
  computer.
- The redrive-family plan was `SCAN actor_updates`: an `OR` with `LIKE` can
  use neither the primary key nor the partial backlog index, so it walks every
  processed update.

## Belief

1. The three probes queue behind any write transaction on the one write
   connection and miss their budget.
2. A probe cancelled on that connection can make `database/sql` and the SQLite
   driver close it, discarding its page cache and schema; the next write pays
   to rebuild them, which lengthens the queue. The teardown stacks are
   consistent with this; no trace ties one teardown to one cancel.
3. The two full scans make the holds long.

## Substrate fix

- Read-only lookups use the WAL read pool: the three probes, Texture's
  SELECTs, the self-development operation store's SELECTs, and the event,
  media, desktop and engineering-slot lookups.
- A partial index `idx_texture_mutations_pending` for the pending rows.
- The redrive family is two primary-key seeks (`UNION ALL` of the exact
  identity and the range `[id#redrive-, id#redrive.)`). This is also a
  correction: `LIKE` read `_` and `%` in an identity as wildcards and matched
  without regard to ASCII case.

## Reads that stay on the write handle

- `PrepareProjection`'s idempotency check, and the run-memory tail that
  allocates the next sequence: a write depends on the answer in its own
  critical section.
- The media prune and seed reads, and the import loops in `graph_home.go`:
  they read in order to write.
- Boot, maintenance and one-shot paths: schema probes (`open.go`),
  `compact.go`, `event_index_trim.go`, `event_table.go`, `wal_bound.go`,
  `vocab_*`, `residue_import.go`, the fingerprint reads.
- `run_memory.go`'s other handle selections were not audited; none is on
  `/health`.

## Remaining error

- Not proved on the live Paper VM. The write pool's wait time and the holder
  counts after deploy are the test.
- Whether the write connection has other long holders is not known.
- A capsule count or another probe may still read through a lock; this change
  covers the three reads the live log named.
