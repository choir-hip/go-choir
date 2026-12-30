# `og_objects` carries a strictly redundant full-table secondary index (`idx_og_objects_kind_owner_computer`)

Date: 2026-12-30
Status: diagnosed; fix implemented on local branch

## Problem

Every row in `og_objects` is indexed by five full-table secondary indexes (`internal/objectgraph/sql_store.go:objectIndexes()`):

1. `idx_og_objects_updated (updated_at)`
2. `idx_og_objects_kind_id (object_kind, canonical_id)`
3. `idx_og_objects_owner_computer_kind (owner_id, computer_id, object_kind, canonical_id)`
4. `idx_og_objects_kind_owner_computer (object_kind, owner_id, computer_id, canonical_id)`
5. `idx_og_objects_kind_owner_updated (object_kind, owner_id, updated_at)`

Indexes (3) and (4) index the exact same four wide columns (`owner_id`, `computer_id`, `object_kind`, `canonical_id`) over every row in `og_objects` — duplicating hundreds of megabytes to multiple gigabytes of index B-tree pages on long-lived stores (such as the Paper's 90 GiB `state.db`) and amplifying WAL page writes on every object insert, update, and delete.

## Evidence & Exhaustive Query Audit

Auditing every `FROM og_objects`, `idx_og_objects_*`, and `INDEXED BY` query across `internal/` and `cmd/` at `eba1ff6827`:

- **`idx_og_objects_updated` (KEEP):** Sole kind-less `ORDER BY updated_at DESC` index (`NewestObjectHeadersSQL`, `ListObjects` without kind).
- **`idx_og_objects_kind_id` (KEEP):** Forced via `INDEXED BY idx_og_objects_kind_id` in `internal/store/texture_source_set_retire.go:807,846`; serves `ListObjectsPage`, `KindMetadataPageSQL`, `KindOutsideRangeSQL`, `ObjectKindExistsSQL`, and `derived_keys.go`.
- **`idx_og_objects_kind_owner_updated` (KEEP):** Serves `(object_kind, owner_id)` ordered by `updated_at DESC` with no sort (`ListObjectsByKindOwnerWhere`, `ListObjectsByOwnerAndBody[Since]`, `ListJSONBodyFieldsByKindOwner`, `KindUsage`, `ListObjects(kind, owner)`).
- **`idx_og_objects_owner_computer_kind` (KEEP):** Serves `(owner_id, computer_id)` without kind (`ReadObjectSnapshot`, `ReadObjectSnapshotFiltered(0)`, `ListObjects(owner, computer)`), `(owner_id)` only, AND all 3-column equality `(owner_id, computer_id, object_kind)` reads (`ReadObjectSnapshotFiltered(n>0)`, `ObjectsByKindOwnerComputerPageSQL`, `bodyPageSQL`, `ListObjects(kind, owner, computer)`).
- **`idx_og_objects_kind_owner_computer` (STRICTLY REDUNDANT — EVEN MULTI-TENANT):**
  - Zero `INDEXED BY idx_og_objects_kind_owner_computer` directives exist anywhere in the repository.
  - Zero queries filter `(object_kind, owner_id)` and order/range on `computer_id` without binding `computer_id = ?`.
  - Every prefix is subsumed:
    - `(object_kind)` -> covered by `idx_og_objects_kind_id` and `idx_og_objects_kind_owner_updated`.
    - `(object_kind, owner_id)` -> covered by `idx_og_objects_kind_owner_updated`.
    - `(object_kind, owner_id, computer_id)` + `canonical_id` -> exact equality permutation of `idx_og_objects_owner_computer_kind (owner_id, computer_id, object_kind, canonical_id)`, yielding the identical `canonical_id ASC` B-tree range seek and zero temporary sort on `ObjectsByKindOwnerComputerPageSQL`, `ReadObjectSnapshotFiltered`, `bodyPageSQL`, and `ListObjects(kind, owner, computer)` — with no single-tenant assumption required.

## Upgrade, Reclaim & Rollback Constraints

- **Avoid blocking boot:** Dropping a multi-GB index in SQLite walks all index B-tree pages onto the freelist in one write transaction. `DROP INDEX` must not run synchronously inside `store.Open` / `EnsureSchema`; instead, `objectIndexes()` stops creating it on fresh/reopened stores, and the existing background maintenance worker (`StartTelemetryRetirement`) runs `DropRedundantObjectIndexes` once settled, followed immediately by bounded chunked `reclaimFreePagesLogged` (`PRAGMA incremental_vacuum` on `auto_vacuum=2` stores).
- **Witness & tape preservation:** Dropping a secondary index mutates zero canonical tape events and zero logical rows read by `ObjectsWitnessQuery` / `computerversion.SQLiteStateExtractor`.
- **Rollback:** Reverting the change restores `idx_og_objects_kind_owner_computer` to `objectIndexes()`, causing `EnsureSchema` (`CREATE INDEX IF NOT EXISTS`) to recreate it automatically on reopen (note: rebuilding on a large store is synchronous at boot, same as any `SchemaDDL` index). No `storeschema` floor bump is required.

## Remaining Error / Unobserved Quantities

- The exact byte size of `idx_og_objects_kind_owner_computer` on the live Paper `state.db` is not measured here (no live queries performed); local tests prove physical page and file-byte reduction on generated `auto_vacuum=2` fixtures and verify query plans before and after `ANALYZE`.
- Dropping an index frees pages to SQLite's freelist and truncates `state.db` via bounded `incremental_vacuum` (up to `incrementalVacuumMaxPages = 250,000` pages per call across wakes when `auto_vacuum=2` and WAL checkpoints are not starved by long readers); reclaiming host sparse image blocks additionally depends on guest `fstrim` / host discard.
