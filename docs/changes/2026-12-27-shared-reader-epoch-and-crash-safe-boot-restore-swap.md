---
date: 2026-12-27
title: Permanent shared-reader epoch and crash-safe journaled boot restore swap
class: red
---
What: Added a distinct permanent minimum shared-reader epoch
(`storeschema.SharedReaderEpoch = 8`, `storeschema.ReaderEpoch()` =
`max(Version, SharedReaderEpoch)`) while keeping the general store schema
`Version = 7` and writer receipt unchanged. `CheckFloor` accepts floors up to
`ReaderEpoch()` and `CheckFloorForEpoch` preserves the epoch-7 refusal path.
Content-sharing activation writes floor 8 before creating tables, marker or
first shared reference; `ProductionStoreRegistry` declares the content marker
at shared-reader epoch 8; `versionfence.RequiredRestoreFloor` returns the
greater of a captured snapshot floor and feature floors required by markers
above `Version`; `store.Open`/`Reopen` raise the shared floor from a restored
or imported content marker before split recovery, writable SQLite open, DDL or any
shared read; the snapshot producer captures at least the shared floor; staged
rematerialize writes the carried floor into the staged workspace before
`store.Open`; builder and capsule release declarations stamp
`storeschema.ReaderEpoch()` so updater `Apply`/`restorePrior` refuse an older
release on a floor-8 shared store while inline receipt-7 downgrade still
works; and `vmctl`'s recovery verifier refuses a guest reporting a store floor
above the host reader epoch before route publication. Replaced the
`internal/autoputer/projection_base.go` boot restore swap with the durable
journaled `internal/store/restore_swap.go` staged swap: state, WAL and SHM
rename errors are returned and rolled back; live telemetry partitions are
moved to a backup rather than deleted before replacement; the restored minimum
floor is written before the shared state appears live; old state, WAL/SHM,
partitions and floor are retained until `Reopen` succeeds and the committed
journal is written; `RecoverRestoreSwap` (called before store open in
`autoputer.Run`, `store.Open` and `materializeProjectionBaseIfNeeded`)
restores the exact original on any uncommitted interruption or keeps the
complete committed new state/partitions and cleans backups. Accepted
genesis/pre-bootstrap seed files without `store_meta` as genesis in the store
fence so existing auto_vacuum seed fixtures keep opening.
Why: Epoch 7 also belonged to binaries without the shared-body reader, so
floor 7 did not block them from misreading content-manifest references, and
the boot restore swap ignored WAL/SHM rename failures, removed live
partitions early, deleted its backup before Reopen, and could not recover
crashes between renames.
Proof: Local disposable fixtures only with Go 1.26.10, `GOMAXPROCS=2 -p 2`:
`internal/storeschema`, `internal/versionfence`, `internal/updater`,
`internal/snapshot`, `internal/vmctl`, `internal/isolatedmigration`,
`internal/contentmanifest`, `internal/storeoffline`, `internal/objectgraph`
and `internal/autoputer` full packages passed; targeted `internal/store`
floor/shared-reader/restore-swap tests and the prior failing incremental
vacuum tests passed; targeted `internal/agentcore`
rematerialize floor/snapshot compatibility tests passed. New fixtures prove:
old epoch-7 floor check refuses shared floor 8 before touching state/sidecars;
shared activation floors before first reference; opening a shared copy
without workspace floor raises it before use; updater refuses epoch-7 release
on floor-8 store before staging/restart and accepts `ReaderEpoch()`/inline
downgrade; vmctl verifier refuses future guest floor; boot restore carries
the shared minimum before the shared state is live; crash at every restore
swap step (journal, old state/WAL/SHM/partitions, floor, new state/partitions,
commit) recovers exact original state+partitions+floor or complete committed
new state+partitions, reopens at snapshot head, verifies source/restored
witness and partition row parity and expected snapshot+tail plan; Reopen and
WAL/SHM rename failures preserve backups and recover original. No deployment,
activation, push, PR, live/private data, native build or review trailer.
Replaced: Floor-7 shared activation, epoch-7 release declaration, and the
un-journaled projection_base boot swap.
Undo: Revert this commit; the epoch constant/floor checks, release
declaration change and swap journal are additive to the non-activated storage
redesign branch. Protected surfaces: guest store compatibility boundaries
(Open/Reopen/content activation/versionfence), snapshot capture/restore and
boot restore swap state/partitions/floor, updater release-floor gate, vmctl
recovery route verification and guest boot path; no Texture canonical writes,
tape/evidence mutation, route projection, acceptance, checkpoint deletion,
auth/session change or private data access. Evidence class: local disposable
production-schema fixtures, not deployed or live. Heresy delta: none.
Remaining risks: not deployed/proved live; vmctl guards the observed guest
floor only and cannot inspect arbitrary guest disks before boot; per-kind
fence declarations beyond store/content remain undone; crash testing uses
deterministic hook crashes and injected rename/Reopen errors, not a power-cut
kernel or real fsync-loss test; no independent two-seat review.
