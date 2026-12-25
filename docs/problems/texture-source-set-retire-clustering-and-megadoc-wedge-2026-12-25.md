# Texture source-set retirement clustering assessment and mega-doc query wedge (2026-12-25)

Standing: built | kind: happened | settled-by: live Paper deploy recovery and scripts/check-live-paper-health through boot+40m retirement window, claim 20261225T2245Z-paper-seq-18825047-clears-and-boot40-retire-stays-ready.

Mutation class: red.

## Why this clustering assessment exists

Per `AGENTS.md` ("Three bugs in one subsystem in a week: stop and write a
clustering assessment before the next fix"), `texture_source_set_retire` hit
three separate P0 incidents on the live Paper VM
(`vm-1669020adcece51c2f5ff9b6df399ef5`, `state.db` ~109 GB) in under 24 hours:

| # | Incident (UTC) | Build | Symptom | Local Fix |
| --- | --- | --- | --- | --- |
| 1 | `2026-12-25T11:03Z` | `239d46bdd96b` | 2 kernel OOM kills; `5.12 GiB` heap (`3.03 GiB` pinned in `states []checked`) | `90b9c5e94`: header-first target resolution + streamed revisions |
| 2 | `2026-12-25T13:09Z` | `90b9c5e94a79` | `1.05 GiB` `expectedEntities` retention + `seq=18788873` wedged at 60 s `inPlaceRecoveryTimeout` | `81875c352`: streamed entity checks, `docsPerOp=1`, `inPlaceRecoveryTimeout=5m` |
| 3 | `2026-12-25T22:10Z` | `51a59d04ece6` | `seq=18825047` wedged `>5m` inside `op 0: texture source set retire: query refs: context deadline exceeded` (`paper:health_unhealthy`, `paper:inference_quiet`) | This commit: covering index without `TEMP B-TREE`, revision-filtered `og_bodies`, `DropBatch` chunked deletes, planner mega-doc/pass/op ref caps |

## Shared root cause across all three incidents

The subsystem bounded **revision count** (`50` revisions/op, `500` revisions/pass)
and later **document count** (`1` doc/op, `50` docs/pass), never **row count
or SQL work per document**. On the Paper, one document at the front of the
`source_ref.doc_id` index holds `~513` revisions with `~1,514` refs and
`~1,382` entities per revision (`~777k` `choir.source_ref` rows, `~4.1 MB`/rev).
Every previous fix peeled off the symptom that fired first (revision RAM ->
entity RAM -> 60 s recovery timeout) while leaving the unbounded doc-wide
query plan and unbounded ref counts untouched.

## Live evidence for incident #3 (`51a59d04ece6`, `seq=18825047`)

- `RetireTextureSourceSetsBacklog` pass 1 ran `21:44:17Z -> 22:05:52Z`
  (`21m 35s`, `107.77 GB` allocated in `boot40-heap.pb.gz`), scanning `500`
  revisions of that single front document: `777,543` `choir.source_ref` rows
  scanned (`1.61 GB` `og_bodies`), `757,151` (`97.4%`) matched.
- `DryRunProjectionBatchAt` (`internal/store/computer_events.go:250`) skips
  `ProjectionOpTextureSourceSetRetire`, so `seq=18825047` (`50` revisions of
  `1` mega-doc, `~75,700` refs) committed via CAS at `22:05:52.01Z`, then timed
  out at `5m00s` (`22:10:52Z`) and on every subsequent 5-minute in-place
  recovery pass (`22:15:52Z`, `22:21:22Z`, `22:26:52Z`, `22:32:27Z`).
- Live goroutine `1117338` proved `(*Tx).QueryContext` ->
  `modernc.org/sqlite.(*stmt).query` -> `Xsqlite3_step` was doing `pread`
  seeks at 23.5–96.5 GB offsets against `state.db` while `agentcore` reclaimed
  `1.75 GiB/min` of page cache (`6,723.4 refaults/s` at `22:30:47Z`).
- `now-heap.pb.gz` (`22:32:03Z`) showed only `0.50 MB` inuse for
  `textureSourceSetRetire`: row #1 was never returned before the 5-minute
  deadline.
- `TestTextureSourceSetRetirePlanUsesIndexes` confirmed why
  `textureSourceSetRetireRefsByDocsSQL` never streamed row #1:
  1. `ORDER BY h.canonical_id` with `k.key_value IN (...)` forced
     `USE TEMP B-TREE FOR ORDER BY`, materializing and sorting all `~777k`
     rows and `1.61 GB` `og_bodies` before returning row #1.
  2. `k.derive_ok = 1` prevented `idx_og_key_index_lookup(key_name, key_value, canonical_id)`
     from being a covering index (`~777k` extra table lookups).
  3. Joining `og_bodies` before filtering by `texture_revision_id` read
     `~701,800` (`~90%`, `1.45 GB`) unrelated revisions' bodies only to discard
     them in Go.
  4. `projectTextureSourceSetRetire` deleted `~75,700` refs one row at a time
     (`~151,400` individual `DELETE` statements across `og_key_index` and
     `og_objects`).

Note: Wave P4a (`texture-retire-stream-rows`, `09ad64a92`) shrinks Go heap
after rows are returned, so it would not have resolved this `Xsqlite3_step`
5-minute pre-row-1 timeout by itself.

## Structural fix (this commit)

1. **Covering index, zero `TEMP B-TREE`, revision filter before `og_bodies`:**
   - Replace `textureSourceSetRetireRefsByDocsSQL` with single-document
     `textureSourceSetRetireRefsByDocSQL(docID, revIDs)` ordered by
     `k.canonical_id` (`SEARCH k USING COVERING INDEX idx_og_key_index_lookup`),
     paired with O(1) `idx_og_key_index_bad` (`derive_ok = 0`) probe beside the
     existing NULL-key probe.
   - Apply the same `textureSourceSetRetireRevFilterSQL` (`COALESCE(json_valid(h.metadata), 0) = 0 OR COALESCE(json_type(h.metadata, '$.texture_revision_id'), '') <> 'text' OR trim(CAST(json_extract(h.metadata, '$.texture_revision_id') AS TEXT)) = '' OR trim(CAST(json_extract(h.metadata, '$.texture_revision_id') AS TEXT)) IN (...)`)
     on both indexed and legacy paths so live apply and replay agree identically
     while skipping `og_bodies` for non-target revisions.
   - Explicit trust boundary: `og_objects.metadata` `$.texture_revision_id` is
     written atomically with `og_bodies` from the same
     `TextureSourceRefGraphRecord` by `lifecycleSourceGraphBatch`; malformed
     metadata, missing/NULL, non-text, or empty/whitespace-only
     `$.texture_revision_id` rows still join `og_bodies` and fail closed.
2. **Batched deletes:** add `objectgraph.(*DerivedKeys).DropBatch` and delete
   verified `source_ref` rows in chunks of 400 (`og_key_index` first, then
   `og_objects`).
3. **Planner row-count bounds (never gating apply/replay):**
   - `textureSourceSetRetireMaxDocRefs = 50000` (skip-doc cursor + fixed spare
     reason `doc_too_large`).
   - `textureSourceSetRetireMaxRefsPerPass = 50000` (admits at least one
     non-oversized document per pass).
   - `textureSourceSetRetireMaxRefsPerOp = 2500` (packs at least one revision
     per op).
4. **Future guard:** keep `docsPerOp = 1`, `inPlaceRecoveryTimeout = 5m`, and
   measure `doc_too_large` counts from drain logs once normal documents clear.

## Local mega-doc scale benchmark (`BenchmarkTextureSourceSetRetireMegaDocScale`, Apple M1)

Synthetic `seq=18825047` shape: 1 document with `50` target revisions
(`75,000` target `source_ref` rows) amid `700,000` unrelated `source_ref` rows
carrying `2 KiB` bodies in `og_bodies` (`775,000` total rows):

- Bounded `doc_too_large` count (`LIMIT 50001`): **`11 ms`**
- `textureSourceSetRetireLoadRows`: **`3.157 s`** (`heapDelta = 64.7 MiB`,
  `refs = 75,000` — all `700,000` unrelated `2 KiB` `og_bodies` skipped)
- `DropBatch` + 400-row chunked `DELETE FROM og_objects` (`75,000` rows):
  **`2.242 s`**
- Combined: **`5.42 s`** (`5419612833 ns/op`) vs live `>5m00s` pre-row-1 timeout.

## Remaining error

- Documents exceeding `50,000` surviving `source_ref` rows are intentionally
  skipped by the live planner (`spared=doc_too_large:<n>`) until normal
  documents drain and a revision-indexed lookup (`source_ref.revision_id` or
  equivalent derived key) is designed to retire mega-docs without scanning a
  whole document's key range.
- A single revision whose own surviving refs exceed `2,500` still packs as a
  1-revision op, and apply/replay never skips mega-docs so historical tape ops
  (including `seq=18825047` on boot replay) always complete identically.
- A row whose outer `h.metadata` is valid JSON with a non-empty text
  `texture_revision_id` naming a non-target revision skips `og_bodies` on both
  live apply and replay (trust boundary: written atomically with `og_bodies`
  by `lifecycleSourceGraphBatch`); malformed metadata and missing/NULL,
  non-text, or empty/whitespace-only `texture_revision_id` still join
  `og_bodies` and fail closed.
- Wave P4a (`09ad64a92`) remains parked pending Seat 1 review for the separate
  Go heap allocation cut on `textureSourceSetRetireLoadRows`.
