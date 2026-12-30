# K23-B2 large-document `choir.source_ref` retirement via `source_ref.texture_revision_id` derived key (2026-12-30)

Standing: undecided | kind: happened | settled-by: pending Tier-2 review and live Paper deploy proof

Mutation class: red.

## Problem

Live Paper storage scans show `1,622,574` surviving `choir.source_ref` rows
(`5,123,310,804` payload bytes in `og_bodies`, plus `og_objects` headers and
indexes). After incident #3 (`docs/problems/texture-source-set-retire-clustering-and-megadoc-wedge-2026-12-25.md`),
documents exceeding `textureSourceSetRetireMaxDocRefs = 50,000` surviving
`source_ref` rows (such as the front mega-doc holding `~777k` refs across
`~513` revisions, `~1,514` refs/revision) are skipped indefinitely with
`spared=doc_too_large`.

## Root cause

1. **Doc-wide ref scan scales with total document refs, not batch refs:**
   `textureSourceSetRetireRefsByDocSQL` scans every `source_ref.doc_id` entry
   of the document in `og_key_index` and performs a primary-key lookup into
   `og_objects` to filter `$.texture_revision_id` before joining `og_bodies`.
   Retiring a `777k`-ref document in bounded ops (`1–2` revisions / `<= 2,500`
   refs per op) through `source_ref.doc_id` alone would scan all remaining
   document refs inside every writer transaction (`O(N_refs * N_ops)`).
2. **Existing `og_key_index` infrastructure already supports multi-family keys
   per object kind with zero SQL schema DDL:**
   `og_key_index` has `PRIMARY KEY (canonical_id, key_name) WITHOUT ROWID`,
   covering index `idx_og_key_index_lookup(key_name, key_value, canonical_id)`,
   partial bad-key index `idx_og_key_index_bad(key_name) WHERE derive_ok = 0`,
   head-bound per-family marks, and resumable online validation cursors, and is
   already skipped by `SQLiteStateExtractor` (`DerivedKeysTable`). However,
   `objectgraph.DerivedKeys.Maintain` only maintained a single family per
   `ObjectKind`, and `choir.source_ref` had only `source_ref.doc_id`.

## Fix design (zero SQL schema DDL, replay-exact)

1. **Add `KeySourceRefRevisionID = "source_ref.texture_revision_id"`** to
   `objectgraph.derivedFamilies` for `choir.source_ref`, using the exact
   trimmed-text expression matching `textureSourceSetRetireRevFilterSQL`:
   ```sql
   CASE json_type(metadata, '$.texture_revision_id')
     WHEN 'text' THEN NULLIF(trim(CAST(json_extract(metadata, '$.texture_revision_id') AS TEXT), char(9, 10, 11, 12, 13, 32)), '')
     ELSE NULL
   END
   ```
   Update `DerivedKeys.Maintain` to maintain all families matching `kind`.
   Existing `Drop`/`DropBatch` already delete by `canonical_id` across all
   `key_name` rows. Existing 4 family mark identities are unchanged, so
   upgraded boots trust them immediately while online `ValidateDerivedKeys`
   (`OnlyNeeded: true`) backfills only `source_ref.texture_revision_id` on the
   read pool in 200-row read pages, chunking repair writes into 50-row write
   transactions (`WriteBatchSize: 50`, `WriteDutyCycle: 0.10`) with resumable
   head-bound cursors.
2. **Replay-exact revision-indexed ref loading (`textureSourceSetRetireRefsByRevSQL`):**
   When both `source_ref.doc_id` and `source_ref.texture_revision_id` are
   validated:
   - Run the O(1) `source_ref.doc_id` NULL/bad-key probes first (any hit fails
     closed and spares all targets identically to existing paths).
   - Run bounded per-document `source_ref.texture_revision_id` NULL/bad-key
     probes (`LIMIT 51`). On clean stores both return 0 rows in O(1). If
     1–50 unrelated legacy rows with valid JSON and non-empty `doc_id` exist,
     clean documents still use `RefsByRevSQL`; if the target document is
     affected, any row has invalid JSON or empty `doc_id`, more than 50 unsafe
     rows exist store-wide, or any target revision ID is `>= 255` runes,
     **fall back cleanly to `source_ref.doc_id`** rather than sparing unrelated
     documents — guaranteeing bit-for-bit identical row selection and witness
     digests across rev-indexed, doc-indexed, and unvalidated legacy replay
     paths on all possible store states.
   - Otherwise, load each target revision via covering index
     `idx_og_key_index_lookup` on `source_ref.texture_revision_id` with
     `metadataDocExpr IN (docKeys)` in `ORDER BY k.canonical_id` (zero
     `TEMP B-TREE`, zero doc-wide scan, `O(refs_in_batch)` in both planner and
     in-tx apply).
3. **Bounded large-doc candidate discovery:**
   When `source_ref.texture_revision_id` is validated and clean for a document,
   `textureSourceSetRetireFindCandidatesDerived` no longer skips documents with
   `> MaxDocRefs` (`doc_too_large`). Instead, it steps revisions of the large
   document using the persisted cursor, counting each distinct revision's
   surviving refs via covering index `idx_og_key_index_lookup`:
   - Single revisions exceeding `textureSourceSetRetireMaxRevRefs` (`2,500`,
     matching `textureSourceSetRetireMaxRefsPerOp = 2,500` and enforced in both
     candidate discovery and `textureSourceSetRetirePlan` for live planning,
     never gating apply/replay) are spared individually as `rev_too_large`
     without blocking sibling revisions of the same document.
   - Cumulative admitted refs per pass stop cleanly at
     `textureSourceSetRetireMaxRefsPerPass` (`50,000`), and total candidate
     index rows scanned per pass are bounded by
     `textureSourceSetRetireMaxCandidateScanRows` (`50,000`) so an all-spared
     large document cannot stall one pass.
   - Packing keeps `docsPerOp = 1`, `revisionsPerOp = 50`, and
     `maxRefsPerOp = 2,500`, followed by existing bounded interim
     `incremental_vacuum` (`65,536` pages/reclaim).
   - While `source_ref.texture_revision_id` is not yet validated (or is unsafe
     for a document), the existing `doc_too_large` guard stays active so normal
     documents continue draining immediately after boot.

## Preservation & rollback guarantees

- **Preserved untouched:** all `choir.source_entity` rows (verified field-for-field
  by primary key, never deleted), untouched `choir.source_ref` rows, revisions
  failing parity, owner-level revisions, canonical tape, witness/SchemaHash/
  TableSchemas/ContentRoot, and all custody/writer/reader gates.
- **Rollback:** `git revert <sha>`. Zero SQL schema DDL or tape op wire-format
  changes; older binaries ignore the extra `key_name` rows in `og_key_index`,
  delete all keys per `canonical_id` on delete, retain the exact 4 pre-existing
  mark identities, and replay every `ProjectionOpTextureSourceSetRetire` op
  identically.

## Remaining error / proof limits

- Local tests prove query plans, bounded O(batch) scans, replay-witness
  identity across all three read paths, custody/entity/partial-parity
  preservation, and physical `auto_vacuum=2` file shrinkage on local fixtures;
  live Paper backfill duration, temporary `og_key_index` peak (~1–1.5 GiB for
  1.62M rows before drain), and net live `state.db` reduction remain to be
  proved on staging after Tier-2 review.
