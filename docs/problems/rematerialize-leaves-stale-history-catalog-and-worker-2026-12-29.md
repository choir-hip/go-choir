# Runtime.RematerializeFromTape leaves history-catalog.db and its catch-up worker bound to the old realization (2026-12-29)

Standing: built | kind: happened | settled-by: local uncached Go tests against 95b3792ae19ec1e94e3e99964f297eeb359ebd5e

Status: fixed locally against pinned SHA 95b3792ae19ec1e94e3e99964f297eeb359ebd5e
(unpushed portable patch in isolated T3 worktree). No live Paper data,
production store, deploy, push, or migration touched.

## Problem (Blocker B2)

During an in-place tape restore (`agentcore.Runtime.RematerializeFromTape`),
the runtime flips `originalMarker`, `originalWorkspace`, and `originalState`
(`""`, `-wal`, `-shm`) into `quarantineDir` and calls
`rt.store.Reopen(originalMarker)`, matching the boot restore path's state
replacement. Unlike boot restore (`store.SwapRestoredStore` ->
`quarantineRestoreCatalog`), `RematerializeFromTape`:

1. Never pauses, unbinds, or closes the guest history archive runtime
   (`historyArchiveRuntime`, `CatchUpWorker`, `RunHistoryReader`, `Catalog`)
   before closing `rt.store` and flipping files.
2. Never quiesces concurrent archive-backed reads in `agentcore.Runtime` or
   `historyread.RunHistoryReader` across the store/catalog replacement window.
3. Never quarantines `store.HistoryCatalogPath(originalState)` (`""`, `-wal`,
   `-shm`, `-journal`) into `quarantineDir`.
4. Never reopens and rebinds a fresh clean guest catalog and catch-up worker on
   the rematerialized store (or rolls back the original catalog and worker if
   the flip fails).

When a computer caught up to head `H2` rematerializes to an earlier accepted
checkpoint `H1 < H2` (or to the same sequence with a divergent event digest),
the old catalog and catch-up worker remain live against the old `H2` cursor.
On the next wake, `CatchUpWorker.drain` hits
`historycatalog.ErrConflict` (`catalog head H2 is beyond projection head H1`),
latches `w.refusal = historycatalog.ErrConflict`, and
`RunHistoryReader.catalogReadError` poisons subsequent archive-backed reads
with `ErrConflict` instead of rebuilding from the restored lineage or falling
back cleanly while catching up.

## Clustering assessment

This is the third defect in the same week within the storage-recovery /
history-catalog boundary (`docs/problems/k23-storage-recovery-2026-12-29.md`),
falling cleanly into the three boundary families already identified:

1. **Restore ownership & catalog parity**: Boot restore (`restore_swap.go`)
   quarantined `history-catalog.db` (`""`, `-wal`, `-shm`, `-journal`) only on
   committed swap and rolled back cleanly on uncommitted failure. In-place
   `RematerializeFromTape` had no corresponding catalog lifecycle, leaving the
   live realization split between restored `state.db` (`H1`) and pre-restore
   `history-catalog.db` (`H2`).
2. **Live-handle quiescence & no rename under live handle**: SQLite WAL/SHM
   catalog files cannot safely be renamed while `CatchUpWorker`,
   `Backfill`, or in-flight `RunHistoryReader` calls hold the open `*sql.DB`.
   Any unmanaged active `RunHistoryReader` installed without a lifecycle
   controller must fail closed before closing `rt.store` or renaming files.
3. **Authority isolation & fail-closed rollback**: Reopen/rollback must remain
   strictly bound to `computerID` and the store's own `HistoryCatalogPath`.
   A failed pause/reopen must never silently fall back to hot-store authority
   (install `RefusingHistoryReader`), a startup refusal must survive rollback,
   and a restarted catch-up worker must inherit the long-lived process context
   rather than a short-lived rematerialize RPC context.

## Failure list (written before fix)

- Rematerializing from `H2` back to `H1 < H2` leaves `history-catalog.db`
  unquarantined, latches `CatchUpWorker` on `ErrConflict`, and breaks
  archive-backed reads instead of quarantining the old catalog and catching up
  a fresh catalog to `H1`.
- Rematerializing over a divergent catalog at the same sequence with a
  different head digest fails with `ErrConflict` instead of quarantining and
  rebuilding cleanly.
- Renaming `history-catalog.db` while `CatchUpWorker`, `Backfill`, or an
  in-flight `RunHistoryReader` holds an open handle causes rename under live
  handle or mixed-lineage reads across the flip.
- An unmanaged live `RunHistoryReader` (installed without a lifecycle
  controller) is not refused before closing the store or renaming files.
- A rollback on `rt.store.Close`, `applyRenames`, or `rt.store.Reopen` failure
  loses or fails to restore `history-catalog.db` (`""`, `-wal`, `-shm`,
  `-journal`), leaves the worker stopped, or clears a prior startup refusal.
- A failed catalog reopen after a committed store flip silently drops to `nil`
  hot fallback instead of installing `RefusingHistoryReader`.
- Restarting the catch-up worker with the rematerialize RPC context kills the
  worker as soon as the RPC finishes.
- Mismatched lifecycle `ComputerID` or `CatalogPath` allows touching another
  computer's or directory's catalog.

## Evidence and belief

- **Static evidence (Helium review B2)**: `internal/agentcore/rematerialize.go:261-287`,
  `internal/store/restore_swap.go:188-219`, `internal/historyread/catchup.go:154-160,228-235`,
  `internal/historyread/reader.go:125-133`.
- **Belief**: Wiring an explicit `RunHistoryLifecycle` contract between
  `autoputer.historyArchiveRuntime` and `agentcore.Runtime`, adding reader
  quiescence in `agentcore` (`runHistoryMu`) and `historyread.RunHistoryReader`,
  quarantining `history-catalog.db` (`""`, `-wal`, `-shm`, `-journal`) inside
  `RematerializeFromTape`'s reversible rename set, and enforcing fail-closed
  authority/reopen rules fixes B2 without widening scope beyond
  `agentcore`, `autoputer`, and `historyread`.
- **Remaining error / residuals to track**: Local uncached Go tests (including
  Postgres-backed `autoputer` E2E and `-race`) prove in-process lifecycle,
  rollback, and quiescence only; staging deployment, real VM restart, and crash
  between `RematerializeFromTape` renames (which unlike boot `restore_swap.go`
  is not journaled on disk) remain outside local proof.
