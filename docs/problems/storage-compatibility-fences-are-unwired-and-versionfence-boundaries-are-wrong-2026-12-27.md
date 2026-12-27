# Storage compatibility fences are unwired and the version fence boundary is wrong (2026-12-27)

Status: open; recorded before the integration. No live Paper data, production
store, deploy or push was touched.

## Problem

The storage redesign branch has a version-fence package
(`internal/versionfence`) and a production-store boundary reader, but the
actual store, updater and snapshot-restore callers do not enforce it at or
before their mutation points. The boundary reader also misstates several real
states:

1. `store.Open`/`Store.Reopen` only check the sidecar floor and `store_meta`
   schema version inside `bootstrap`; they do not use the version fence before
   SQLite opens/writes. A store with an unknown/future kind marker, an invalid
   `content_sharing` marker, or a missing `store_meta.schema_version` can be
   mutated or accepted before the later code notices.
2. `updater.Apply` and `updater.restorePrior` check the schema receipt/floor
   files but never read the real store markers. A store carrying an unknown
   content-sharing marker (whose bodies an older release would misread as
   inline JSON) can pass the updater gate.
3. Guest snapshot restore (`internal/autoputer/projection_base.go` and the
   staged restore in `internal/agentcore/restore_snapshot.go`) verifies the
   snapshot's head/witness but not its store markers or captured store floor,
   and the boot restore removes the live state file before the snapshot is
   fully verified.
4. `versionfence.StoreFenceFromStore` treats the persisted schema receipt (the
   last writer, not necessarily this reader) as a required exact reader epoch,
   so a safe older-receipt legacy store is refused while a valid current store
   must have received the current receipt first. `CheckStore(nil, …)` also
   dereferences the nil registry instead of returning `ErrMalformed`.
5. `readStoreMarkers` treats an empty `store_meta.content_sharing` value as if
   the key were absent, while `store.installContentCodecIfConfigured` refuses
   it as an unknown marker.
6. `EnableTextureContentSharing` writes the marker and may write shared body
   references without raising the store floor first, so a copy can be opened
   by an older binary (or a release below the reader epoch) before the first
   reference makes the incompatibility visible.

## Evidence

- `internal/versionfence/store.go`: `StoreFenceFromStore` sets `epoch` from the
  receipt; `readStoreMarkers` skips empty `content_sharing`; `fence.go`
  `CheckStore` formats `r.Epoch` before a nil check and requires exact epoch
  equality; `CheckRestore` requires exact epoch equality.
- `internal/store/open.go`: only `storeschema.CheckFloor` precedes
  `migrateHeaderBodySplitIfNeeded`; `bootstrap` rewrites
  `store_meta.schema_version` after opening SQLite, and
  `installContentCodecIfConfigured` runs after DDL.
- `internal/updater/updater.go`: `checkStateCompatibility` and `restorePrior`
  read only `store-schema.json` and `store-floor.json`; no marker check reads
  the state database.
- `internal/autoputer/projection_base.go`: closes `live` and removes
  `state.db` before `snapshot.Install`; `VerifySnapshotFile` checks witness/head
  but no version fence or snapshot floor; `snapshot.Record` carries no floor.
- `internal/store/content_manifests.go`: `EnableTextureContentSharing` writes
  content tables and the `content_sharing` marker without `storeschema.WriteFloor`.

## Belief

The version fence can be enforced at every real mutation boundary without
activating sharing, migration or deployment: existing-store Open/Reopen checks
markers and receipt/floor read-only before split migration/DDL; updater Apply
and restorePrior check the real store before staging/swapping/restarting;
snapshot restore verifies captured markers/identity/floor in the unsealed file
before replacing anything; and content-sharing activation raises the floor to
the current reader epoch before writing the marker or any reference. Legacy
schema v1, pre-receipt stores, genesis, interrupted split recovery and existing
floor semantics remain accepted.

## Remaining error

No live activation, migration, real/private data read, deploy, push, PR,
delivery or independent two-seat review. Snapshot compatibility still uses
disposable local fixtures; the version fence cannot distinguish two builds
that declare the same reader epoch without a version/feature marker.

## Failure list, written before the implementation

- `versionfence`: nil registry must return `ErrMalformed`, not panic; a real
  store with an older writer receipt (6) must pass store/restore checks while a
  future receipt (8) refuses; an empty `content_sharing` marker is malformed.
- `store`: existing-store Open refuses future/missing schema markers, unknown
  or empty `content_sharing`, malformed/future receipt and future/malformed
  floor before changing the state file or sidecar; failed Reopen leaves the
  original store and target untouched; legacy schema v1 split recovery and
  current Open/Reopen still pass; interrupted split recovery still passes;
  content-sharing activation floors a copy with zero revisions before the
  first reference.
- `updater`: real-store Apply refuses unknown/future/malformed markers and
  future floor before staging or swapping; restorePrior refuses an
  incompatible store before swapping back or restarting the guest; old-receipt
  and current real stores still apply.
- `snapshot`: boot and staged restore refuse unknown/future/malformed snapshot
  store markers, mismatched snapshot identity/head and a snapshot captured at
  a future floor, leaving the live/original store and sidecar bytes untouched;
  old-floor/current snapshot-plus-tail restores still pass.

## Integration follow-up (2026-12-27)

The fence is now wired at the local mutation boundaries and the boundary
defects above are repaired: store schema v1/v2 markers are separate from the
prior-writer receipt (safe older receipt accepted, future refused), nil
registry returns `ErrMalformed`, empty `content_sharing` is malformed, and
content-sharing activation writes floor 7 before its marker/tables/first
reference. `store.Open`/`Reopen`/split recovery check the real store/workspace
before mutation while preserving genesis, legacy v1 and interrupted split
recovery; updater Apply/restorePrior check the real store before staging/
swapping/restarting; boot snapshot restore stages state and partitions and
checks markers/identity/captured `StoreFloor` before replacing the live store,
and staged rematerialize checks the live store before staging. Disposable
local fixtures prove refusals leave the original/live state byte-unchanged
and old/current/reopen/snapshot+tail controls pass. Remaining holes: not
deployed or proved live, vmctl not wired, per-kind markers beyond
store/content not declared, a same-epoch (7) pre-sharing binary cannot be
distinguished by floor alone, and there is no independent two-seat review.
Follow-up 2026-12-27: the same-epoch shared-body gap is closed by the
permanent shared-reader epoch 8 (see
[shared-content-reader-epoch-and-boot-restore-swap-2026-12-27.md](shared-content-reader-epoch-and-boot-restore-swap-2026-12-27.md)),
vmctl's recovery verifier guards the observed guest floor, and the boot
restore swap is journaled and crash-recoverable.
