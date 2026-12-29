---
date: 2026-12-27
title: Real store compatibility fences at Open, updater, and snapshot restore
class: orange
---
What: `internal/versionfence` now separates the store schema marker (legacy
migratable `choir.guest-store.v1` and current `choir.guest-store.v2`, reader
epoch 7) from the persisted writer receipt, accepts a prior writer receipt at
or below the reader as a safe legacy upgrade, refuses future receipts/floors,
refuses a nil registry with `ErrMalformed` instead of dereferencing it, treats
an empty `store_meta.content_sharing` value as malformed (matching the store's
refusal), requires the current reader epoch for a shared-body marker, and
exposes read-only boundary checks (`CheckWorkspacePath`,
`CheckRestoreStorePath`, `CheckRestoreMarkersPath`). `store.Open`/`Reopen` and
the split migration run the real store/workspace fence before any split
mutation, SQLite open, DDL or receipt/floor write, while accepting legacy
schema v1, pre-receipt workspaces, interrupted split recovery and genesis.
`updater.Apply` and `restorePrior` check the real guest store markers, receipt
and floor before staging/swapping/restarting, keeping receipt-only synthetic
fixtures compatible. Snapshot restore checks captured store markers, exact
snapshot identity/head and captured `StoreFloor` in the unsealed file before
replay; boot restore stages the snapshot and partitions and leaves the live
empty store open and unchanged on refusal, and staged rematerialize checks the
live store before creating staging. `EnableTextureContentSharing` raises the
store floor to reader epoch 7 before writing the marker, tables or first
shared reference.
Why: The storage redesign's version fence was only exercised by a standalone
test and mismodeled prior-writer receipts, nil registries, empty content
markers and shared-body downgrade ordering; the actual store, updater and
snapshot-restore callers could accept or mutate an incompatible store before
noticing.
Proof: Local disposable fixtures with Go 1.26.10, `GOMAXPROCS=2 -p 2`:
`internal/versionfence` full package passes including new nil-registry,
older-receipt and empty-content-marker boundary tests;
`internal/store` new Open/Reopen/floor-before-first-reference tests pass and
targeted split/floor/content-sharing/snapshot tests pass; `internal/updater`
full package passes including real-store Apply/restorePrior refusal and
old/current receipt controls; `internal/snapshot` full package passes;
`internal/agentcore` targeted snapshot/rematerialize/staged floor tests pass;
`internal/autoputer` targeted boot restore marker/identity/floor/tail tests
pass; `internal/isolatedmigration`, `internal/contentmanifest`,
`internal/storeoffline`, `internal/objectgraph` full packages pass. No live
Paper data, production store, deploy, push, PR, migration activation or
deletion was run.
Replaced: Standalone/unwired version-fence checks and receipt-exact store
epoch semantics; no production sharing or migration activation.
Undo: Revert this commit; the fence checks and snapshot `StoreFloor` record
field are additive/opt-in and no production activation or data migration is
introduced.
Limits: Not deployed or proved live; vmctl is not wired; per-kind markers
beyond store/content are not declared; a same-epoch (7) binary predating the
content-sharing marker is not distinguishable by floor alone (floor blocks
older epochs and updater releases below 7; shared-store upgrades still need
a build/version declaration outside this change); no independent two-seat
review.
