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

## Scope of Affected Production Callers (`len(kinds) > 0 && keep == nil`)

The kind-scoped unfiltered branch in `SQLStore.ReadObjectSnapshotFiltered`
serves **all** callers passing `len(kinds) > 0 && keep == nil` (not only World
Machine):

1. `internal/objectgraph/wm_backend.go` (`ScopedBackend.LoadScope`, called by
   `internal/worldmachine/store.go` `Store.loadSnapshot`): passes 6
   `choir.wm_*` kinds (`entity`, `source`, `event`, `backing`, `citation`,
   `settlement`) with `keep == nil`.
2. `internal/store/lifecycle.go` (`ListLifecycleTrajectoriesByOwner`): passes 1 kind
   (`choir.trajectory`) with `keep == nil`, then re-sorts in Go by
   `UpdatedAt DESC, TrajectoryID ASC` and truncates to `limit`.

Filtered reads (`keep != nil`) and all-kinds reads (`len(kinds) == 0`) remain
on the existing paths.

## Remaining Error / Non-Claims

1. **Do not transfer baseline's body-only rate to the candidate's joined pass:**
   Live Paper's `04:02Z` measurement (`791,116` bodies / `600,445,900 B` in
   `39.855s`, `~19,850 bodies/sec`) measured baseline Phase 2 reading
   `og_bodies` alone after Phase 1 had already scanned `og_objects`. Candidate
   Step 2 reads **both** `og_objects` and `og_bodies` in each `256`-rowid batch,
   so baseline's body-only rate cannot be transferred to predict candidate Step
   2 wall time on live Paper.
2. **No live Paper timeout or live RSS claim:** Local non-race benchmark
   results run on a synthetic warm-OS-cache APFS fixture (`100,000` rows /
   `60,000` WM rows). Post-GC retained heap for the returned `[]Object` slice is
   **identical** between baseline and candidate (`1.30M` full objects remain a
   large in-memory payload regardless of query plan). Neither 90s timeout
   elimination nor live guest RSS reduction is claimed until measured on
   deployed staging/Paper.

## Durable Working-Set Reduction Options (Caller-Needs Assessment)

Grounded in the actual callers above (assessment only; zero runtime changes in
this branch):

1. **Streaming batch decode inside `ScopedBackend`/`worldmachine.loadSnapshot`
   (near-term peak-heap reduction, zero API change):** `Store.loadSnapshot`
   currently receives a materialized `[]objectgraph.Object` slice for all
   `1.30M` objects and holds it live while JSON-decoding every body into
   `*worldmachine.Snapshot` maps (`Entities`, `Sources`, `Events`, `Backings`,
   `Citations`, `Settlements`), never uses `obj.Metadata`, and immediately
   discards tombstones (`obj.Tombstone == true`). Streaming `256`-row batches
   directly into `*worldmachine.Snapshot` inside the single `ReadOnly`
   transaction avoids holding both the raw `[]Object` slice and the decoded
   maps simultaneously, and skips `og_objects` canonical re-sorting when the
   caller populates unordered maps.
2. **Skip tombstones before `og_bodies` lookup (measure live fraction first):**
   Both `ScopedBackend.LoadScope` (`wm_backend.go:84`) and
   `worldmachine.loadSnapshot` (`store.go:270`) drop `obj.Tombstone == true`
   after fetching the body. Filtering `h.tombstone = 0` before reading
   `og_bodies` eliminates wasted body I/O and allocation proportional to the
   live tombstone ratio (which must be measured first rather than assumed).
3. **Split hot vs cold `choir.wm_*` kinds (primary durable working-set bound):**
   If live `1,298,039` WM rows are predominantly live non-tombstone rows, query
   plan improvements alone still read and retain every object on cold cache
   fill. Measuring per-kind row/byte counts across the 6 `choir.wm_*` kinds
   first will show whether monotonically growing audit/history kinds
   (`KindBacking`, `KindCitation`, settled `KindEvent`/`KindSettlement`)
   dominate over active `Entities`/`Sources`. Moving cold kinds to on-demand
   indexed queries (or bounded active-horizon projections with archival) bounds
   both load time and steady-state RSS.
4. **Avoid full-cache invalidation storms (`worldmachine/snapshot_cache.go`):**
   `SnapshotCache.ApplyObjects` (`snapshot_cache.go:149`) calls
   `c.Invalidate(scope)` on any single tombstoned WM write (forcing a full
   cold reload of all `1.30M` rows), and drops an in-flight reload if pending
   writes exceed `maxPendingWrites` (`4096`). Applying tombstone removals
   in-place to the cached snapshot avoids unnecessary full reloads.
5. **Bound `ListLifecycleTrajectoriesByOwner` (`internal/store/lifecycle.go:1851`):**
   Because this caller immediately re-sorts by `UpdatedAt DESC, TrajectoryID
   ASC` and slices to `limit`, an indexed `ORDER BY updated_at DESC LIMIT ?`
   read would avoid scanning all historical `choir.trajectory` rows as
   trajectory count grows.

## Red-Ceremony Assessment: Narrow Typed WM Cold-Load Projection (2026-12-30)

- **Mutation class:** `red` (touches canonical object-graph read projection and
  World Machine cold-load cache fill path; requires two-seat non-author review
  before landing).
- **Conjecture delta:** `worldmachine.Store.loadSnapshot` is the sole
  production caller of `ScopedBackend.LoadScope`. Even after `dac5f315e7`'s
  joined read eliminated SQLite's temp B-tree, cold loads still materialize a
  full `[]objectgraph.Object` (`216 B/row` + unused `Metadata` + 6 unused
  header fields), copy it into a second `out []Object` slice inside
  `LoadScope`, hold the SQLite `ReadOnly` transaction open through canonical
  sorting, and retain `out []Object` simultaneously while decoding into
  `*worldmachine.Snapshot` maps. Introducing a narrow optional projection
  (`ProjectedScopeObject` / `ReadObjectSnapshotProjected` /
  `LoadScopeProjected`) for `SQLStore` cold loads closes the SQLite read
  transaction before canonical sorting and JSON decoding, drops unused header
  columns and the `LoadScope` slice duplicate, and clears each projected row
  slot as it decodes while preserving exact canonical collision/error order,
  custody checks, WAL-gap handoff, slot serialization, and fallback parity.
- **Protected surfaces:** `internal/objectgraph` read custody (`checkReadKinds`),
  snapshot slot serialization (`snapshotSem`), WAL maintenance handoff
  (`beforeSnapshot`), `ErrMissingBody` integrity (including tombstoned rows),
  failure-timing redaction (`safeRegisteredKindSummary`), and
  `internal/worldmachine` `SnapshotCache` consistency/isolation (Laws L1–L9).
  No guest-security host/tap surface (`nix/guest-security-surfaces.txt`) is
  touched; generic `LoadScope` and `ReadObjectSnapshotFiltered` remain intact.
- **Evidence class:** Local `-race` unit/contract suites (`internal/objectgraph`,
  `internal/worldmachine`, `internal/store`, `GOMAXPROCS=2 -p=1`) plus
  separated unsampled repeated interleaved timing medians and sampled heap
  measurements on a normal populated DB without `ANALYZE` and fresh
  single-connection read pool per run. **Not** live/staging proof; no
  extrapolation of local timings to live Paper. Precommitment claim
  `20261230T0522Z-k23-wm-projected-cold-load` remains `status: open`.
- **Rollback:** Revert the commits on this branch (`git revert <head>..<base>`
  back to `dac5f315e7`); zero schema, tape, or persisted-format changes.
- **Heresy delta:** Adds one narrow optional read interface
  (`ProjectedSnapshotStore`) strictly for typed scope cold loads rather than
  mutating generic `ReadObjectSnapshotFiltered` semantics or streaming inside
  an open SQLite read transaction (which would extend WAL snapshot pinning
  across CPU-bound JSON decoding and break canonical collision/error order).

### Projection review, 2026-12-30

At c4315ab153 the common slot counter can pass even if the WM load takes
the generic path. A projected failure is logged as a filtered read despite
counting only live, body-verified rows as kept. An empty list of kinds at
the backend can also widen a projected request to the whole scope. Require
a direct SQL dispatch witness, refusal before any fallback for empty kinds,
and a distinct projected failure label with exact partial counters. Keep
generic all-kind semantics and aggregate slot-avoidance tests unchanged.
