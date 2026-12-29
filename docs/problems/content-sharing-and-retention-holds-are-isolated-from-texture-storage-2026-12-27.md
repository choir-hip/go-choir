# Content sharing and retained dependency holds are isolated from Texture storage and retirement (2026-12-27)

Status: open; recorded before the integration. No live Paper data or production
store was read or changed.

## Problem

`internal/contentmanifest` and `internal/retentiondeps` were added by
`78af85fa20` as additive, tested packages, but nothing calls them:

1. **Content blocks are a side store, not derived storage.** A Texture
   revision is written as a full `choir.texture_revision` object
   (`internal/store/texture.go`, `internal/store/lifecycle.go`,
   `internal/store/texture_turn.go`) into `og_objects`/`og_bodies`; every
   revision repeats `content`, `body_doc`, source entities and other shared
   bytes. `internal/contentmanifest` writes immutable SHA-256 blocks into a
   filesystem directory beside a store and is never invoked by the canonical
   Texture write/replay path. No production-schema parity test proves that a
   shared-block representation reconstructs the exact original revision bytes
   and hash, isolates owners, survives an interrupted write, or restores and
   rolls back exactly.
2. **Retirement choices ignore content dependencies and real readers.** The
   existing retirement planners (`internal/store/texture_source_set_retire.go`,
   `run_memory_retire.go`, `telemetry_retire.go`, `actor_wake_retire.go`) make
   their own decisions. `internal/retentiondeps` is an in-memory ledger with
   no bridge to `storagelifecycle`'s derived baseline/declarations (where
   historical readers, dependencies, privacy, hot lookback and restore stay
   unknown/retained) or to the real code readers listed in the storage
   redesign. A shared block or revision has no live dependency accounting, and
   an unknown, live or unsupported reader cannot block a planned retirement.
3. **Cost evidence is missing.** The recorded first-slice design explicitly
   lists content manifests as unwired and says no production block-manifest
   writer or migration exists (`docs/design/storage-redesign-first-slice-2026-12-27.md`
   §6). There is no measurement of the physical guest-store cost versus the
   logical shared-payload saving, and no list of what remains before any
   activation or reclamation.

## Evidence

- `internal/contentmanifest/store.go` only has `Open(dir)` and filesystem
  blocks; grep for callers finds only its own test.
- `internal/retentiondeps/ledger.go` only has an in-memory `Ledger`; grep for
  callers finds only its own test.
- `internal/store/texture.go:512` (`createRevision`) and
  `internal/store/lifecycle.go:4450+` / `texture_turn.go` build the complete
  `types.Revision` body and write it through the projection tape into
  `og_bodies` (via `internal/store/project.go:249`, `projectObject`).
- `internal/objectgraph/sql_store.go` reads full `og_bodies.body` in
  `scanObject`/`attachBodies`; direct SQL readers include
  `internal/store/texture_source_set_retire.go:623` and
  `internal/store/object_graph_fingerprints.go:59`.
- The storage redesign reader inventory and unknown-retained baseline are in
  `docs/design/storage-redesign-first-slice-2026-12-27.md` §3 and
  `docs/evidence/storage-lifecycle-inventory-2026-12-27.json`.

## Belief

Integrating the shared immutable blocks into the guest store's derived
representation, rebuilt in the same transaction as the canonical projection
write/replay and verified by exact body byte/revision-hash parity, can store
unchanged revision content once per owner without changing the canonical tape,
revision identity or authority. It can be activated only in an isolated copy
(`EnableTextureContentSharing`), not in production boot. A retirement plan
that projects the same derived content nodes into `retentiondeps` and also
loads real reader holds from the lifecycle baseline/declarations will refuse
every unknown, live or unsupported reader, and will delete nothing.

## Remaining error

The measurement is fixture-scale, not a Paper reading; no live migration,
activation, deletion, reclamation or archive-reader cutover is proved. Raw SQL
body readers outside the objectgraph (witness query, vocabulary migration and
residue import) still read the stored `og_bodies.body` bytes directly and are
explicitly outside the opt-in representation. The canonical tape remains
unchanged and still holds full canonical revision bodies.

## Integration (2026-12-27)

`internal/contentmanifest` now has guest-store SQL tables and owner-scoped
verified reconstruction; `objectgraph` has an opt-in body codec; `store`
installs and migrates it only on an explicit isolated copy through
`EnableTextureContentSharing` (production boot never calls it). Production-
schema integration tests prove exact body byte/revision-hash parity across
migration, live writes, tape replay, reopen and isolated migration
restore/rollback; cross-owner refusal; interrupted write/migration rollback;
and measured physical-vs-logical reduction. `internal/retirementplan` derives
real manifest/block dependency nodes from those tables and blocks retirement
on unknown/live/unsupported readers, unknown lifecycle inventory and live or
unresolved dependencies; allowed plans only mark the ledger logically with a
receipt and delete nothing. Production retirement loops remain untouched and
no activation or deletion occurred.

## Integration follow-up — shared-body raw SQL readers and fence boundaries (2026-12-27)

The raw SQL reader gaps are closed for shared Texture bodies. The logical
witness now restores canonical body bytes before hashing through a row decoder
(`objectgraph.DecodeContentBodyReference`/`WitnessLogicalTables`) and fails on
corrupt content; vocabulary migration, serving/replay fences, revert and
residue import decode shared references before parsing and re-encode through
the active codec on write (revert restores exact reference bytes); offline
logical measurement reconstructs shared bodies for per-kind logical bytes
while keeping stored-column bytes exact in the denominator, and refuses
missing content tables/markers or corrupt blocks. Retiring still remains
blocked: the audited readers are live hot-store readers and no production
activation, migration or deletion occurred. Version fences were verified
against real isolated restore/reopen boundaries on a production-schema sealed
fixture (valid, future/unknown/missing markers, future floor/receipt,
missing/ambiguous head, wrong restore identity/head, migrated shared reopen
parity and exact rollback); they still are not a production boot/restore gate.

## Integration follow-up — consumer inventory binding (2026-12-27)

`internal/retirementplan` now uses a private immutable consumer inventory
(`auditedReaders`; `KnownReaders` returns a copy) bound by a source-audit test
to real hot-reader call sites, including the lifecycle transaction source-run
memory and retirement selection holds. `PlanEvaluated` consumes the existing
`storagelifecycle.Evaluation` authority; unaudited kinds, unproved
caller-supplied `supported` overrides and unproved new supported readers fail
closed. The allowed path remains only a logical ledger receipt with no row or
block deletion; production retirement loops and live retention are unchanged.
See [direct-hot-readers-and-unbound-retirement-consumer-inventory-2026-12-27.md](../problems/direct-hot-readers-and-unbound-retirement-consumer-inventory-2026-12-27.md)
and the 2026-12-27 change entry
`history-reader-carry-and-consumer-retirement-gate`.
