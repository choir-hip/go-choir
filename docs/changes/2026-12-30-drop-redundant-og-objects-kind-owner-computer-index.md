---
date: 2026-12-30
title: Drop redundant idx_og_objects_kind_owner_computer secondary index
class: orange
---
What: Removed `idx_og_objects_kind_owner_computer ON og_objects(object_kind, owner_id, computer_id, canonical_id)` from `objectgraph.objectIndexes()`, exported `objectgraph.RedundantObjectIndexes()`, and wired `Store.DropRedundantObjectIndexes` into `StartTelemetryRetirement` followed by bounded `reclaimFreePagesLogged`.

Why: `og_objects` carried two full-table 4-column secondary indexes over the same four columns in different prefix orders (`idx_og_objects_owner_computer_kind` and `idx_og_objects_kind_owner_computer`). Every query in the repository that filters `computer_id` also equality-binds `owner_id` and `object_kind`, and every shorter prefix `(object_kind)` and `(object_kind, owner_id)` is already served by `idx_og_objects_kind_id` and `idx_og_objects_kind_owner_updated`. Removing the duplicate index avoids maintaining an entire redundant B-tree over all `og_objects` rows on writes and shrinks `state.db` footprint on upgraded `auto_vacuum=2` stores without blocking boot (`store.Open`) or altering logical state, witness digests, or the canonical tape.

Proof: Not yet deployed to staging (local review candidate on `t3/k23-drop-redundant-og-index-dec30`). Local uncached proofs verify DDL omission and preservation of all four required full indexes (`TestObjectIndexDDLOmitsRedundantKindOwnerComputerAndPreservesRequiredIndexes`), `EXPLAIN QUERY PLAN` stability before and after `ANALYZE` across all 17 `og_objects` query shapes (`TestAllObjectQueriesPreserveIndexedPlansWithoutKindOwnerComputerIndex` and `TestScopePagePlanSeeksTheKindOwnerComputerIndex`), non-blocking `store.Open`, idempotent drop, reopen non-recreation, witness SHA-256 parity, physical `state.db` file shrinkage on `auto_vacuum=2` stores, background `StartTelemetryRetirement` wake execution, and rollback index recreation (`TestDropRedundantObjectIndexesUpgradeReclaimReopenWitnessAndRollback` and `TestStartTelemetryRetirementDropsRedundantIndexAndReclaimsPages`). Live Paper index byte savings remain to be measured after review/deploy.

Replaced: Maintaining both `idx_og_objects_owner_computer_kind` and `idx_og_objects_kind_owner_computer` on every `og_objects` row.

Undo: Revert this commit; restoring `idx_og_objects_kind_owner_computer` to `objectgraph.objectIndexes()` causes `EnsureSchema` (`CREATE INDEX IF NOT EXISTS`) to recreate the index cleanly on next open with no schema-floor change.
