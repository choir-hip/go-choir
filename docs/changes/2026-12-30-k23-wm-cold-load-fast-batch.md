---
date: 2026-12-30
title: WorldMachine cold load and object graph body batches
class: red
---
What: Give the detached WorldMachine load five minutes. Keep the two phases
so header filtering, body locality, error attribution and progress counts
stay intact. Fetch up to 999 sorted rowids per query (1,354 queries for
this snapshot, down from 5,284). Contiguous keys use a bounded range.
Sparse batches use a `VALUES` CTE `CROSS JOIN` against `og_bodies` so
SQLite always performs `(rowid=?)` point seeks without scanning or
walking intervening rowids before or after `ANALYZE`.

Why: On Paper at 67614648fa49, header queries took 2 ms but iteration,
including scanning twelve fields, retaining and ordering 1,352,540 headers,
took 53.366 s. After a further 36.574 s only 368,890 bodies (295,624,999
decoded bytes) had arrived in 1,441 batches. The 90 s deadline discarded
the load. The trace cannot separate query overhead from I/O and decoding.

Failure list before implementation:
- A caller timeout aborts the shared load, blocks the caller or forces a reload.
- Empty or analyzed plans scan a table or sort in a temporary tree.
- Batches read unselected bodies, lose canonical order, miscount progress,
  hide missing keys or return compressed frames.

Proof: Local EXPLAIN on empty and analyzed fixtures showed primary key
searches without temporary sorts. The filtered and unfiltered zstd reads
preserved canonical order. A simulated 15 s caller left a two-minute load
running and the next acquisition reused it. Not proved on Paper. Check
cold load completion, memory pressure and subsequent cache use.

Replaced: 90 s shared deadline and 256-key body lookups.

Undo: Revert this change. No schema or persisted encoding changes.
