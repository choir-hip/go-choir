---
date: 2026-12-27
title: Verified archive passivated carry, runtime cursor parity and fail-closed retirement consumer inventory
class: orange
---
What: Closed the remaining safe history-reader parity gaps and bound retirement
planning to the real hot-reader consumer inventory. `historycatalog` adds the
guest `history_catalog_run_records` table, cursor-invalidation triggers and a
legacy-catalog `run_record_schema` marker; the production projection recorder
extracts every verified `choir.run` object version (canonical id, owner,
metadata agent id, body digest, update time, tombstone, opaque handle) into
the catalog atomically with its tape step. `historyread.RunHistoryReader`
adds `ReadLatestActorRunMemoryEntries`: it verifies the run-record stream
against the sealed tape, applies latest-tombstone/invalid-body removal and the
store's shared copy/state/order rules, then reads the first candidate with a
verified message or compaction entry through the verified run-memory reader
and recorded retirements. The runtime exposes `LatestActorRunMemoryEntries`
and `MaxInboxCursorForAgent`; Texture carry (`carryActorConversation`,
`LatestTextureActorMemorySourceRun`), the runtime max-cursor path and
`runtimeCursorStore` use the verified archive when coverage is complete
through the exact projection head and fall back to the complete hot store/cache
only on `ErrIncomplete`; unavailable/corrupt archive data is a visible refusal.
`internal/retirementplan` now uses a private immutable consumer inventory
bound by a source-audit test to real hot-reader call sites (adding
`run_memory.lifecycle_source` and `run_memory.retirement_selection`,
`max-cursor` and content/storage consumers), refuses unaudited kinds and
unproved caller-supplied `supported` overrides, and adds `PlanEvaluated` to
consume the existing `storagelifecycle.Evaluation` authority directly.
Why: The audit found passivated carry and the runtime max-cursor path still
read the hot store even when verified archive coverage existed, lifecycle
transaction source-run memory and retirement selection were missing from the
retirement reader inventory, and the planner's mutable hand list plus
caller `supported` overrides could bypass fail-closed retirement checks.
Lifecycle transaction source-run memory remains an explicit hot hold because it
is an atomic store transaction validating the source memory tail and delivery
set; putting a host archive lookup inside the canonical write lock without a
transactional head/tail precondition is not safe. Retirement selection remains
live write authority. No retire op, retire loop, retention rule or live
reclamation changed; no canonical writes, tape changes, deletion or production
activation occurred.
Proof: Local disposable production-schema fixtures only, Go 1.26.10:
- `GOTOOLCHAIN=go1.26.10 GOMAXPROCS=2 go test -p 2 ./internal/historycatalog ./internal/historyread ./internal/retirementplan ./internal/storagelifecycle ./internal/retentiondeps ./internal/contentmanifest ./internal/objectgraph -count=1` passed.
- `GOTOOLCHAIN=go1.26.10 GOMAXPROCS=2 go test -p 2 ./internal/autoputer -count=1` passed, including new `TestRuntimeHistoryArchivePassivatedCarryParity` (real production-schema guest store, real appender/tape/host Postgres/opaque transport, passivated and completed runs, cursor-only newer run fall-through, cross-agent/cross-computer exclusion, recorded retirement, incomplete fallback, corrupt-catalog refusal) and `TestRuntimeHistoryArchiveRuntimeCursorParity` (covered archive, owner/agent/channel scoping, incomplete fallback, caught-up archive, corrupt refusal).
- `GOTOOLCHAIN=go1.26.10 GOMAXPROCS=2 go test -p 2 ./internal/agentcore -run 'TestRunEventsRoute|TestModelProvenance|TestCost|TestRunAcceptance|TestRunMemory|TestCarry|TestInboxCursor|TestRetention|TestTexture' -count=1` passed, including new fake-reader carry and runtime-cursor-store tests for covered, incomplete and corrupt archive paths.
- `GOTOOLCHAIN=go1.26.10 GOMAXPROCS=2 go test -p 2 ./internal/store -run 'TestListEventsCallSitesAreClassified|TestRunMemory|TestMaxInboxCursor|TestRetention|TestLifecycleSource|TestTextureContentSharing' -count=1` passed.
- Race: `go test -race -p 2 ./internal/historycatalog ./internal/historyread ./internal/retirementplan -count=1`; new targeted autoputer carry/cursor tests and new targeted agentcore carry/cursor tests passed.
- `scripts/check-entries`, `scripts/check-doc-standing`, `scripts/check-goal-files` passed.
- Full `./internal/agentcore -count=1` hit the go test 600 s default timeout in this environment; targeted changed-path tests and race runs passed. Full `./internal/store` was not rerun (previously 459 s); targeted retention/reader/cursor/content-sharing tests passed. No live/deployed proof.
Replaced: Direct hot-store passivated carry selection on runtime paths, the
runtime max-cursor cache bypass, the mutable hand-written `KnownReaders`
registry and unproved `ReaderSupported` override path, and stale design
remaining-work/hold descriptions.
Undo: Revert this commit. The catalog table/marker are additive on the
working branch; existing catalogs without the run-record marker report
`ErrIncomplete` and runtimes fall back to the complete hot store. No
production activation or migration to undo.
Protected surfaces: read-only tape/evidence and archived canonical receipts,
guest history catalog schema/readers, runtime run-memory/carry/cursor reads and
retirement-planning gate. No canonical writes, tape mutation, route projection,
acceptance, provider calls, auth, checkpoint/restore/version-fence swap or
retention-rule changes; no deletion or live data.
Evidence class: local disposable production-schema fixtures and isolated fake
host lookup; not deployed, not live.
Limits: no production activation or Paper measurement; passivated carry and
runtime max cursor still fall back to hot rows on incomplete coverage and
remain live holds; lifecycle transaction source-run memory, retirement
selection, direct-store cursor cache and handler fallbacks remain explicit hot
holds; no real kind is eligible for retirement execution; catalog `Open` still
validates the verified step prefix once and uses one SQLite connection.

### December 29 — require reader support for the same kind (red)

Remove the name-only fallback from declared and caller-supplied reader
checks. Both paths allowed an otherwise eligible synthetic plan before
the fix. Both now retain the data when only another kind has an audit.
The matching-kind positive control still passes. Uncached retirementplan,
retentiondeps and storagelifecycle suites passed on Go 1.26.10. This
changes planning only and grants no deletion authority. Roll back by
discarding the candidate. No deployed proof.
