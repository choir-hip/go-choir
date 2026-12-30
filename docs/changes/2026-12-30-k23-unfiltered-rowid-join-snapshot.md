---
date: 2026-12-30
title: Single-pass covering-index and rowid-batch LEFT JOIN for unfiltered ReadObjectSnapshotFiltered
class: orange
---
Standing: built | kind: happened | settled-by: local RED/GREEN plan proof, permanent >512-row -race tests, disposable non-race ABBA 100k-row benchmark on 03d426dda0, and repo gates; independent lane CI and live Paper proof still required

What: Replaced the kind-scoped unfiltered (`len(kinds) > 0 && keep == nil`)
path in `SQLStore.ReadObjectSnapshotFiltered` (`internal/objectgraph/sql_store.go`,
`internal/objectgraph/split_test.go`,
`internal/objectgraph/snapshot_unfiltered_plan_test.go`). This path serves
**all** kind-scoped unfiltered production callers — currently
`ScopedBackend.LoadScope` (`internal/objectgraph/wm_backend.go`, called by
`worldmachine.Store.loadSnapshot` for 6 `choir.wm_*` kinds) and
`ListLifecycleTrajectories` (`internal/store/lifecycle.go`, for 1 kind
`choir.trajectory`). Filtered reads (`keep != nil`) and all-kinds reads
(`len(kinds) == 0`) are unchanged.

For `len(kinds) > 0 && keep == nil`, inside the existing single read-only
transaction:
1. **Step 1 (`obj_id` covering scan + sort):** Scans `obj_id` per deduplicated
   kind via `SELECT obj_id FROM og_objects WHERE object_kind = ? AND owner_id =
   ? AND computer_id = ?` (`USING COVERING INDEX
   idx_og_objects_kind_owner_computer`, zero temp B-tree, `8 B/row`; records
   full scope count in `IDsSelected`, preserves pre-query cancellation as
   `phase=header_query`), then sorts `obj_id`s ascending once
   (`slices.Sort(objIDs)`).
2. **Step 2 (joined header+body rowid batches):** Fetches headers and bodies
   together in ascending `snapshotFetchBatch` (`256`) rowid batches directly
   into a single pre-sized `[]Object` slice, reusing `objectColumnsSQL`,
   `objectFromSQL`, and shared `scanObjectRow`:
   `SELECT h.obj_id, <objectColumnsSQL> FROM og_objects h LEFT JOIN og_bodies b
   ON b.obj_id = h.obj_id WHERE h.obj_id IN (...) ORDER BY h.obj_id`
   (`SEARCH h USING INTEGER PRIMARY KEY (rowid=?)` + `SEARCH b USING INTEGER
   PRIMARY KEY (rowid=?) LEFT-JOIN` on both empty and `2,130`-row `ANALYZE`
   schemas with all `256` placeholders, zero temp B-tree, `K + ceil(N/256)`
   queries vs baseline `1 + ceil(N/256)`). Selecting `b.obj_id` distinguishes
   SQL `NULL` bodies from missing `og_bodies` rows (`ErrMissingBody`,
   `phase=body_fetch`), while partial joined `HeadersScanned`/`HeadersKept`/
   `HeadersTombstone` are reported alongside full scope `IDsSelected`.
3. **Step 3 (in-place canonical sort):** Releases `objIDs`, checks `ctx.Err()`
   before and after sorting, and sorts `objects` in-place by `CanonicalID ASC`
   under separate `CanonSort` duration / `phase=canon_sort`.

Zero schema changes, zero filtered windowing, zero boot-gate changes, zero
timeout changes.

Why: Live Paper (`a485b0fd71`) timed out at `90s` on 6-kind unfiltered WM
snapshots even after confirmed live WAL resets (`04:02Z`: `1,298,039` headers in
`40.186s` query + `9.764s` iter, then `791,116` bodies / `600,445,900 B` =
`572.63 MiB` in `39.855s`), spending `~50s` in baseline Phase 1's `USE TEMP
B-TREE FOR ORDER BY` and retaining `[]HeaderRow` (`224 B/row`), `[]Object`
(`216 B/row`), and `[]lookup` simultaneously during `attachBodiesWithStats`
([problem record](../problems/wm-six-kind-snapshot-unfiltered-temp-sorter-2026-12-30.md)).
Baseline's `og_bodies`-only rate is **not** transferred to candidate Step 2's
joined `og_objects LEFT JOIN og_bodies` query, and **no live Paper timeout
elimination or live guest RSS reduction is claimed until deployed**.

Proof: Claim `20261230T0403Z-k23-unfiltered-rowid-join-snapshot` (`status: open`,
premature `true` settlement retracted; independent lane CI and deployed proof
still required):
- In-tree base SQL control vs candidate `EXPLAIN QUERY PLAN` (`TestReadObjectSnapshotUnfilteredPlanNoTempSorter` on both empty schema and `2,130`-row populated+`ANALYZE` schema with actual `256` placeholders): base `snapshotHeadersSQL(6)` plans `USE TEMP B-TREE FOR ORDER BY`, whereas candidate `snapshotKindObjIDsSQL` plans `USING COVERING INDEX idx_og_objects_kind_owner_computer` and `snapshotObjectsByIDSQL(256)` plans `SEARCH h USING INTEGER PRIMARY KEY (rowid=?)` + `SEARCH b USING INTEGER PRIMARY KEY (rowid=?) LEFT-JOIN` with zero temp B-tree.
- Uncached Go `1.26.10` `-race` suites on `03d426dda0`:
  - `internal/objectgraph` (`TestReadObjectSnapshotUnfiltered|TestReadObjectSnapshotFiltered|TestHeaderReadsReadNoBody|TestBodyReadsSeekBodiesByRowid|TestSnapshotGapTiming|TestScopedBackend`, including `>512`-row multi-batch scrambled parity, SQL `NULL` + `X''` + tombstone coverage, duplicate/unsorted kinds, concurrent `INSERT`/`UPDATE`/`DELETE` after ID selection, batch-2 `ErrMissingBody` exact partial counters vs full `IDsSelected`, pre-query `header_query` cancel, post-ID `body_fetch` cancel, and pre/post-sort `canon_sort` cancel): `PASS` (`24.731s`)
  - `internal/worldmachine` (`TestSnapshotCache`): `PASS` (`5.214s`)
  - `internal/store` (`TestWALMaintenanceSnapshotGap`): `PASS` (`11.039s`)
  - `go vet ./internal/objectgraph ./internal/worldmachine ./internal/store`: `PASS`
- Disposable non-race balanced ABBA benchmark on final runtime code `03d426dda0` (`100,000` rows / `60,000` WM / `222.09 MiB` DB / `2.00 MiB` SQLite cache, symmetric per-run heap reset, [README](../evidence/k23-unfiltered-rowid-join-2026-12-30/README.md)): `PASS` (`49.527s`), exact full-output SHA-256 parity (`17ceb68249ee5154...`):
  - Full elapsed mean: Baseline `2.321s` (`p1_headers=1.943s` + `p2_bodies_only=378ms`) vs Candidate `1.727s` (`step1_obj_ids=123ms` + `step2_joined_batches=1.477s` + `step3_canon_sort=125ms`) (**`-25.6%`**); note `step2_joined_batches` is `3.9x` slower than `p2_bodies_only` because it reads both tables per batch.
  - In-flight peak memory: `peak_heap_alloc` `139.55 MiB` -> `134.01 MiB` (`-4.0%`, noisy under `GOGC=100` with `B1=141.24 > A1=135.92`); `peak_heap_inuse` `156.52 MiB` -> `141.74 MiB` (`-9.4%`).
  - Cumulative allocation vs retained heap: `total_alloc` `314.60 MiB` -> `254.91 MiB` (`-19.0%`, `9` vs `15.5` GCs); **`mallocs` increased `+4.0%`** (`3,064,324` -> `3,186,833`); **`post_gc_retained` is identical** (`91.41 MiB` vs `91.41 MiB`).
  - Queries: `241` (`6 + 235`) vs `236` (`1 + 235`).
- Repo gates: `check-entries`, `check-doc-standing`, `check-goal-files`, `check-test-hang-guards.sh`, `check-guest-floor-paths`, `check-guest-security-epoch`, `lockscope`.

Replaced: `snapshotHeadersSQL(len(kinds))` + `attachBodiesWithStats` execution specifically for `len(kinds) > 0 && keep == nil` inside `ReadObjectSnapshotFiltered`.

Undo: Revert both runtime commits in reverse order (`git revert 03d426dda03c001aeb8d12c3db4af2ab7266e956 302fd7ede06bb5700ba9f1c11af7a4815c1e9c15`), plus any subsequent docs-only evidence commit on this branch if rolling back the branch as a whole.
