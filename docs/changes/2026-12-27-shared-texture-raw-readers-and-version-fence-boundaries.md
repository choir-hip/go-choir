---
date: 2026-12-27
title: Shared Texture raw SQL readers and real version-fence boundaries
class: orange
---
What: Shared Texture bodies are now decoded through one verified helper
(`objectgraph.DecodeContentBodyReference`) by the logical state witness
(`computerversion.LogicalTable.DecodeRow`), vocabulary migration/serving and
replay fences/revert, and residue snapshot export; migration/revert writes
re-encode through the active content codec so sharing and exact reference
bytes survive a migrate/revert cycle. Offline logical measurement
(`internal/storeoffline`) reconstructs shared content-manifest references for
per-kind logical body bytes, counts stored-column bytes exactly in its
denominator, records the content-sharing marker and shared body accounting,
and refuses missing content tables or corrupt/missing blocks. The retirement
audit now records those readers as live hot-store readers rather than
unsupported raw-body readers, so retirement stays blocked. `internal/versionfence`
gains real boundary readers for production-schema stores (`StoreFenceFromStore`,
`SnapshotRefFromStore`, `RestoreManifestFromStore`, `CheckStorePath`,
`CheckRestorePath`) covering store_meta schema/content-sharing markers,
persisted receipt epoch and floor, and the single projection-head snapshot
reference.
Why: Shared Texture bodies were previously visible only through the objectgraph
codec; raw SQL readers hashed/parsed/exported/counted the compact reference
JSON instead of canonical bytes or missed corruption, and the version fence
had only synthetic schema tests with no real store/workspace/restore boundary.
Proof: Local tests (Go 1.27.5, -p 2): `internal/store` new
`TestTextureSharedBodiesLogicalWitnessParityAndCorruptionRefusal`,
`TestTextureSharedBodiesVocabMigrationFenceRevertByteParity`,
`TestTextureSharedBodiesResidueSnapshotCanonicalParityAndCorruptionRefusal`
pass; `internal/storeoffline`
`TestOfflineMeasurementReconstructsSharedTextureBodiesAndRefusesCorruption`
and existing production-schema reading pass; `internal/versionfence` new
`TestVersionFenceAtRealIsolatedRestoreAndReopenBoundaries` (including real
`Store.Reopen` adoption of a restored copy and exact rollback) plus existing
fence tests pass; `internal/retirementplan` new
`TestRawSQLSharedBodyReadersAreLiveAndStillBlockRetirement` and existing gates
pass. All fixtures are disposable production-schema stores under temp dirs;
no Paper/private data read, no production activation, migration, deletion,
native build, push or PR.
Replaced: Direct raw `og_bodies.body` interpretation in the logical witness,
vocabulary migration/fence/revert, residue import and offline logical
measurement; retirement reasons for those readers.
Undo: Revert this commit; content sharing remains opt-in only on copies
carrying the explicit marker and production boot never activates it.
Protected surfaces: read-only fixture/witness/offline reads and disposable
isolated migration workspaces; no canonical writes, tape mutation, route
projection, acceptance, provider calls, auth or privacy changes. Limits: the
version fence is not yet a production `store.Open`/updater/restore/vmctl gate
and per-kind markers beyond store/content are not wired; no Paper sealed
measurement, live activation, content migration, retirement or deletion was
run; the content-table reader audit remains open.
