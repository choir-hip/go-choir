---
date: 2026-12-30
title: Bound Capture Router learning cold load to tail window in pages (P0)
class: orange
---

Why: On live Paper (`20786c93b0`), `routerLearningSnapshot` timed out on four consecutive flushes (`capture router: read learning fold; failing closed and retrying on a later flush: objectgraph sql: records by inbox seq: context deadline exceeded`), leaving Capture Router unable to route new events and triggering P0 alert `paper:inference_quiet`. Reading all-time `learning:<owner>` and `corroboration:<owner>` rows from sequence 0 in one unbounded SQLite query exceeded `routerLearningLoadTimeout` (30s) after cold boot on the 97 GB store, then discarded progress and repeated on every flush.

What: Added `Runtime.listLearningInboxWindow` in `internal/agentcore/learning_record.go` and switched `routerLearningSnapshot` to read at most the newest `4,096` sequence numbers of `learning:<owner>` and `512` sequence numbers of `corroboration:<owner>` (2x the 256-item attempt cache) via `InboxHead` point lookup and `500`-seq pages. Full inspection APIs (`LearningRecords`, `CorroborationAttempts`) remain unchanged. Added `TestRouterLearningColdLoadBoundsTailWindowAndPages` in `internal/agentcore/event_flush_stall_test.go`.

Replaced: Monolithic `(0, 0]` all-time scans of `learning:<owner>` and `corroboration:<owner>` inside `routerLearningSnapshot`.

Proof: Local uncached Nix Go 1.26.10 tests (`TestEventFlushStall*`, `TestRouterLearningColdLoadBoundsTailWindowAndPages`, `TestCaptureRouter*`) and repository gates (`check-entries`, `check-doc-standing`, `check-guest-security-epoch`). Live Paper recovery (`scripts/check-live-paper-health` exit 0 and `paper:inference_quiet` cleared) to be proved after deploy.

Undo: Revert this commit (`git revert <sha>`). No SQL schema, wire format, or persisted record format changed.
