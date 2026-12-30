# Paper 6-kind unfiltered `ReadObjectSnapshotFiltered` 90s timeout (`USE TEMP B-TREE FOR ORDER BY` + two-array retention)

Standing: governing | kind: happened | settled-by: live a485b0fd71 failure timing logs (03:42Z, 03:52Z, 04:02Z) and local EXPLAIN QUERY PLAN proof

## Problem

Live Paper (`a485b0fd71`) continues to hit 90-second timeouts on unfiltered
6-kind World Machine `ReadObjectSnapshotFiltered` calls (`keep == nil`), even
after live WAL worker resets are confirmed:

- `03:42:39Z`: `phase=header_query` (`1m30.009s`), `total=1m30.018s`, `slot_wait=0`, `snapshot_gap=0`, `begin_tx=9ms`, `kinds_count=6`, `filtered=false`, `headers_scanned=0`.
- `03:52Z`: `1,298,035` headers kept (`header_query=72.841s`, `header_iter=14.617s`), then `35,256` bodies / `24,940,810 B` (`23.79 MiB`) in `2.542s` before deadline; guest RSS `2.66 GiB`, `3.86 GiB` `MemAvailable`.
- `04:02Z`: `1,298,039` headers (`header_query=40.186s`, `header_iter=9.764s`, Phase 1 total `49.950s`), then `791,116` bodies / `600,445,900 B` (`572.63 MiB`, mean `759 B/body`, `~19,850 bodies/sec`, `~14.37 MiB/s`) in `39.855s` before the 90s deadline.

## Evidence & Root Cause

For `len(kinds) > 0 && keep == nil`, `SQLStore.ReadObjectSnapshotFiltered`
executes:

1. Phase 1 (`snapshotHeadersSQL(6)`): `SELECT <headers> FROM og_objects WHERE owner_id = ? AND computer_id = ? AND object_kind IN (?,?,?,?,?,?) ORDER BY canonical_id`. On the existing schema (`idx_og_objects_kind_owner_computer ON og_objects(object_kind, owner_id, computer_id, canonical_id)`), SQLite plans `SEARCH og_objects USING INDEX idx_og_objects_kind_owner_computer (...)` + `USE TEMP B-TREE FOR ORDER BY`, scanning `og_objects` in hash-ordered `canonical_id` sequence and blocking row 1 until all 6 kinds are sorted.
2. Phase 2 (`attachBodiesWithStats`): copies `kept []HeaderRow` into a second full `out []Object` array plus an `order []lookup` slice, then fetches `og_bodies` in `256`-row ascending `obj_id` batches (`1 + ceil(N/256)` queries total).

## Candidate Design Under Test (`len(kinds) > 0 && keep == nil` Only)

Scope strictly to `len(kinds) > 0 && keep == nil` (leaving `len(kinds) == 0` and
`keep != nil` untouched, with zero schema, boot-gate, or timeout changes):

1. Collect `obj_id`s per deduplicated kind via `SELECT obj_id FROM og_objects WHERE object_kind = ? AND owner_id = ? AND computer_id = ?` (`USING COVERING INDEX idx_og_objects_kind_owner_computer`, zero temp B-tree, `8 B/row` = `9.90 MiB` raw for `1,298,039` rows).
2. Sort `obj_id`s ascending once (`slices.Sort(objIDs)`).
3. Fetch headers and bodies in one single ascending `obj_id` pass of `snapshotFetchBatch` (`256`) rows directly into ONE `objects := make([]Object, 0, len(objIDs))` slice:
   ```sql
   SELECT h.obj_id, h.canonical_id, ..., b.obj_id, b.body
   FROM og_objects h
   LEFT JOIN og_bodies b ON b.obj_id = h.obj_id
   WHERE h.obj_id IN (?,?,...,?)
   ORDER BY h.obj_id
   ```
   (`SEARCH h USING INTEGER PRIMARY KEY (rowid=?)` + `SEARCH b USING INTEGER PRIMARY KEY (rowid=?) LEFT-JOIN`, zero temp B-tree, `K + ceil(N/256)` queries — matching the old path's `1 + ceil(N/256)` within `K-1` queries, avoiding both `[]HeaderRow` and `[]lookup` retention, distinguishing missing `og_bodies` rows via `!bObjID.Valid` vs SQL `NULL` bodies).
4. Release `objIDs` and sort `objects` in-place by `CanonicalID ASC`.

## Remaining Error / Non-Claims

Live Paper at `1,298,039` rows requires fetching `~1.30M` full objects
(`~940 MiB` of bodies at `759 B/body` mean). At the `04:02Z` observed rate of
`~19,850 bodies/sec`, fetching all `1,298,039` bodies alone projects to `~65.4s`,
leaving a tight margin under `90s` even if Phase 1 overhead drops sharply.
Local non-race benchmark results are evaluated on a balanced-order synthetic
fixture only — **no live Paper gain is claimed until deployed**, and this
candidate is recommended to hold if local non-race measurements are
inconclusive.
