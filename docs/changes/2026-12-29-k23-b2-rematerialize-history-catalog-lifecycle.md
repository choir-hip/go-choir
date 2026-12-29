---
date: 2026-12-29
title: Quarantine history-catalog.db and manage archive runtime lifecycle on Runtime.RematerializeFromTape (K23 B2)
class: red
---
What: Wired an explicit RunHistoryLifecycle seam between autoputer.historyArchiveRuntime and agentcore.Runtime, added pointer-backed reader quiescence/Close on historyread.RunHistoryReader, held Runtime.runHistoryMu.RLock across all ten archive-backed read paths (including GET /api/runs/{id}/events), quarantined history-catalog.db ("", -wal, -shm, -journal) inside Runtime.RematerializeFromTape's reversible rename set, rolled back both store and catalog on rename or store-reopen failures, failed closed with RefusingHistoryReader on pause or post-flip catalog-open errors, refused rematerialize when an active unmanaged RunHistoryReader or mismatched computer/catalog authority is present, and updated autoputer/run.go shutdown and start-context hooks so both healthy and startup-refused archives close and restart on the process lifetime context.

Why: Helium red review blocker B2 found that Runtime.RematerializeFromTape flipped state.db without pausing/closing the history catch-up worker or quarantining history-catalog.db, causing CatchUpWorker.drain to hit ErrConflict (catalog head H2 beyond projection head H1 or divergent digest) and poisoning archive-backed reads instead of rebuilding cleanly from the restored lineage.

Proof: Pre-fix reproduction TestRematerializeFromTapeQuarantinesHistoryCatalogAndRebuildsWorker failed at 95b3792ae19ec1e94e3e99964f297eeb359ebd5e with worker ErrConflict (catalog head 7 beyond projection head 5) and unquarantined history-catalog.db. Post-fix local uncached proof in Nix dev shell (Go 1.26.10): go vet across historyread/agentcore/autoputer clean; go test -race -count=1 passed for historyread (11.70s), agentcore rematerialize/history tests (146.33s), and autoputer rematerialize archive tests (42.27s); full uncached suites passed for historyread, autoputer (86.61s), actorruntime (20.16s), apihandler (2.70s), plus agentcore restore/rematerialize/checkpoint/history suites (37.65s); claim 20261229T1450Z-k23-b2-rematerialize-history-catalog-lifecycle settled true. Not proved on staging or live VMs; full agentcore shard suite and CI not run in this isolated worktree.

Replaced: Unmanaged rematerialize flips that left history-catalog.db and the prior CatchUpWorker/RunHistoryReader attached across in-place tape restores and unlocked reader/head lookups across rematerialize.

Undo: Revert the portable patch against 95b3792ae19ec1e94e3e99964f297eeb359ebd5e (no schema, migration, or wire-format change).
