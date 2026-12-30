---
date: 2026-12-30
title: Single-pass covering-index and rowid-batch LEFT JOIN for unfiltered ReadObjectSnapshotFiltered
class: orange
---
Standing: built | kind: happened | settled-by: local RED/GREEN plan proof, permanent >512-row -race tests, disposable non-race ABBA 40k-row benchmark, and repo gates; live Paper effect unproved until deployed

What: Replaced only the kind-scoped unfiltered (`len(kinds) > 0 && keep == nil`)
path in `SQLStore.ReadObjectSnapshotFiltered` (`internal/objectgraph/sql_store.go`,
`internal/objectgraph/split_test.go`,
`internal/objectgraph/snapshot_unfiltered_plan_test.go`). Filtered reads
(`keep != nil`) and all-kinds reads (`len(kinds) == 0`) are unchanged.

For `len(kinds) > 0 && keep == nil`, inside the existing single read-only
transaction:
1. Scans `obj_id` per deduplicated kind via `SELECT obj_id FROM og_objects WHERE
   object_kind = ? AND owner_id = ? AND computer_id = ?` (`USING COVERING INDEX
   idx_og_objects_kind_owner_computer`, zero temp B-tree, `8 B/row`).
2. Sorts `obj_id`s ascending once (`slices.Sort(objIDs)`).
3. Fetches headers and bodies together in ascending `snapshotFetchBatch` (`256`)
   rowid batches directly into a single pre-sized `[]Object` slice:
   `SELECT h.<headers>, b.obj_id, b.body FROM og_objects h LEFT JOIN og_bodies b
   ON b.obj_id = h.obj_id WHERE h.obj_id IN (...) ORDER BY h.obj_id`
   (`SEARCH h USING INTEGER PRIMARY KEY (rowid=?)` + `SEARCH b USING INTEGER
   PRIMARY KEY (rowid=?) LEFT-JOIN`, zero temp B-tree, `K + ceil(N/256)` queries
   vs baseline `1 + ceil(N/256)`). Selecting `b.obj_id` distinguishes SQL `NULL`
   bodies from missing `og_bodies` rows (`ErrMissingBody`, `phase=body_fetch`).
4. Releases `objIDs` and sorts `objects` in-place by `CanonicalID ASC`.

Zero schema changes, zero filtered windowing, zero boot-gate changes, zero
timeout changes.

Why: Live Paper (`a485b0fd71`) timed out at `90s` on 6-kind unfiltered WM
snapshots even after confirmed live WAL resets (`04:02Z`: `1,298,039` headers in
`40.186s` query + `9.764s` iter, then `791,116` bodies / `600,445,900 B` =
`572.63 MiB` in `39.855s`), spending `~50s` in Phase 1's `USE TEMP B-TREE FOR
ORDER BY` and retaining both `[]HeaderRow` (`224 B/row`) and `[]Object`
(`216 B/row`) plus `[]lookup` simultaneously
([problem record](../problems/wm-six-kind-snapshot-unfiltered-temp-sorter-2026-12-30.md)).
No live Paper gain is claimed until deployed.

Proof: Claim `20261230T0403Z-k23-unfiltered-rowid-join-snapshot` (settled `true`):
- RED on unmodified `a485b0fd71`: `TestReadObjectSnapshotUnfilteredPlanNoTempSorter`
  failed showing `USE TEMP B-TREE FOR ORDER BY`.
- GREEN uncached Go `1.26.10` `-race` suites:
  - `internal/objectgraph` (`TestReadObjectSnapshotUnfiltered|TestReadObjectSnapshotFiltered|TestHeaderReadsReadNoBody|TestBodyReadsSeekBodiesByRowid|TestSnapshotGapTiming|TestScopedBackend`, including `>512`-row multi-batch scrambled parity, SQL `NULL` + `X''` + tombstone coverage, duplicate/unsorted kinds, concurrent `INSERT`/`UPDATE`/`DELETE` after ID selection, and `ErrMissingBody` in batch 2): `PASS` (`53.697s`)
  - `internal/worldmachine` (`TestSnapshotCache`): `PASS` (`9.481s`)
  - `internal/store` (`TestWALMaintenanceSnapshotGap`): `PASS` (`10.730s`)
  - `go vet ./internal/objectgraph ./internal/worldmachine ./internal/store`: `PASS`
- Disposable non-race balanced ABBA benchmark (`40,000` rows / `24,000` WM / `86.79 MiB` DB / `1.00 MiB` SQLite cache, [README](../evidence/k23-unfiltered-rowid-join-2026-12-30/README.md)): `PASS` (`16.692s`), exact full-output parity, `-27.8%` wall time (`404ms` vs `291ms`), `-22.1%` `TotalAlloc` (`124.54 MiB` vs `96.96 MiB`), `100` vs `95` queries.
- Repo gates: `check-entries`, `check-doc-standing`, `check-goal-files`, `check-test-hang-guards.sh`, `check-guest-floor-paths`, `check-guest-security-epoch`, `lockscope`.

Replaced: `snapshotHeadersSQL(len(kinds))` + `attachBodiesWithStats` execution specifically for `len(kinds) > 0 && keep == nil` inside `ReadObjectSnapshotFiltered`.

Undo: Revert this commit (`git revert <sha>`).
