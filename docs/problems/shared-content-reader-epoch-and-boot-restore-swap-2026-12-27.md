# Shared content has no distinct reader epoch and the boot restore swap is not crash-safe (2026-12-27)

Status: open; recorded before the fix. No live Paper data, production store,
deploy, push or destructive operation was touched.

## Problem

Two blocking review findings on the storage redesign branch:

1. **Epoch 7 is not a shared-body reader epoch.** `EnableTextureContentSharing`
   wrote `storeschema.Version` (7) as the store floor. Epoch-7 binaries
   predate the shared-body codec, so they accept floor 7 and read a
   content-manifest reference as inline revision JSON. A distinct permanent
   minimum shared-reader epoch is needed, separate from `storeschema.Version`
   so normal inline stores keep epoch-7 receipts and inline downgrade behaviour.
   The captured minimum must travel into a restored workspace before the first
   shared reference is read, and the updater, vmctl and boot restore must guard
   the epoch before mutation/reopen.
2. **The boot restore swap loses or mixes state and partitions.** In
   `internal/autoputer/projection_base.go` the swap ignored `-wal`/`-shm`
   rename errors, removed live telemetry partitions before installing the
   snapshot's, discarded `.restore-old` before `Reopen`, and had no durable
   journal, so a crash between renames could not be recovered and a Reopen
   failure left new state with no backup.

## Evidence

- `internal/storeschema/schema.go`: `Version = 7` is the general store epoch;
  `internal/store/content_manifests.go` wrote `storeschema.Version` as the
  content-sharing floor; `internal/versionfence/store.go` declared content
  sharing at epoch 7.
- `internal/autoputer/projection_base.go`: `_ = os.Rename(statePath+suffix,
  backupState+suffix)` ignored WAL/SHM failures; `_ = os.RemoveAll(actualPartitions)`
  ran before replacement; backup removals ran before `live.Reopen`; no swap
  journal existed.
- `internal/agentcore/restore_snapshot.go` / `internal/autoputer/projection_base.go`
  restored state and partitions without carrying the snapshot's captured
  minimum reader floor into the destination workspace.

## Belief

A permanent `SharedReaderEpoch = 8` in `storeschema` can be used as the content
floor while `storeschema.Version` stays 7: old epoch-7 binaries check
`floor > Version` and refuse before opening SQLite; new binaries accept floors
up to `ReaderEpoch() = max(Version, SharedReaderEpoch)`; new releases declare
`ReaderEpoch()` so the updater refuses older releases on shared stores while
inline receipt-7 stores still downgrade. `store.Open` raises the shared floor
when a restored/imported store carries the content marker; staged and boot
restores write the captured minimum floor before the first shared state is
installed/opened. The boot restore swap becomes a journaled staged swap with
backups of state, WAL/SHM, partitions and floor retained until `Reopen`
succeeds and committed; every interrupted step recovers to all-original or
all-new.

## Remaining error

Local disposable production-schema fixtures only; no deployment, activation,
push, PR, private data or independent two-seat review. The vmctl guard can
verify an observed guest store floor against the host's known reader epoch,
but vmctl cannot inspect an arbitrary guest data image before boot.

## Failure list, written before the implementation

- **epoch**: `storeschema.SharedReaderEpoch` is distinct from `Version`;
  floor 8 passes the new reader, fails an epoch-7 reader before any SQLite
  open/state write, and inline receipt-7 stores keep downgrade behaviour.
- **shared activation/restore**: content activation writes floor 8 before
  marker/tables/first reference; a shared store opened without a workspace
  floor raises it before SQLite open; old epoch-7 reader refuses the shared
  copy before reading shared bodies; an old snapshot without captured floor
  but with the content marker still requires floor 8; a captured minimum
  (floor 8) is written into the restored workspace before first shared
  reference in staged and boot restore.
- **updater/vmctl**: updater refuses a release declaring epoch 7 on a floor-8
  store before staging/swapping/restart and accepts a release declaring
  `ReaderEpoch()`; `restorePrior` refuses the old release on a shared store;
  inline epoch-7 release still applies to an inline store; vmctl recovery
  verifier refuses a guest reporting a store floor above the host's reader
  epoch before publishing the route.
- **swap**: crash after each rename/floor/write step recovers either the exact
  original state+partitions+floor or the complete new state+partitions, never
  mixed; WAL/SHM rename failures are returned and roll back; Reopen failure
  keeps journal and backups intact and the next recovery restores the
  original; committed recovery cleans backups only after Reopen succeeds;
  restored production-schema store reopens at the snapshot head and matches
  the source snapshot/partition bytes plus the expected replay tail.
