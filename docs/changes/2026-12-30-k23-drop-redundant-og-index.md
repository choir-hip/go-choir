---
date: 2026-12-30
title: Retire Paper's duplicate object scope index
class: red
---
What: Fresh stores omit idx_og_objects_kind_owner_computer. The first ready
telemetry wake checks both definitions and drops the historical index before
the existing bounded incremental vacuum. SQLite can reuse free pages at
commit. File shrink depends on incremental vacuum and checkpoint progress.

Why: The owner-first index covers a whole computer and a single kind in it.
The kind-first copy adds a full index write per object. Train 2 explicitly
selected that copy for filtered snapshots. The historical witness includes
its SQL, so dropping it without compatibility handling changes the schema
hash and content root even when no object changes.

Proof: Local empty and skewed ANALYZE plans, full logical witness comparison,
v1 snapshot file verification, WAL reader, reopen and incremental vacuum tests.
Live savings and the duration of SQLite's single writer transaction are not
proved. Optional list filters and whole-store reads retain existing sorts or
walks where the required order or coverage demands them.

Replaced: The duplicate scope tree and the kind-first snapshot hint. Routing
and snapshot reads use the owner-first tree. Whole snapshots order materialized
objects by canonical ID in Go. Active split logical tables retain the missing
historical index entry for witness v3. Present definitions are still hashed.

Undo: Revert and recreate the historical index from the old object index DDL
before running a binary that requires it. Allow disk and writer time for the
rebuild. Old binaries cannot verify a post-drop v1 file until the historical
index is restored. Page-digest verification is unchanged.
