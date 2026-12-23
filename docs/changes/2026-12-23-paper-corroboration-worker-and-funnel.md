---
date: 2026-12-23
title: Paper decoupled corroboration search worker and periodic throughput funnel
class: orange
---
What: In `internal/agentcore/capture_router.go` and the new
`internal/agentcore/capture_router_worker.go`, a promising single-origin event
no longer runs its 7-20s host corroboration search while the per-owner
`routerGuard` is held. Under the guard the router checks eligibility and the
verified-public visibility/owner-private IFC gate, reserves one of a fixed
non-blocking worker slot semaphore (`corroborationSearchWorkers=4`) BEFORE
writing the durable pre-dispatch `CorroborationAttempt` claim, marks
`(owner, computer, attemptID)` in flight, and starts the worker; when all
slots are busy the event is skipped unclaimed on that pass and retried when a
worker frees a slot, so no claimed job sits queued burning its deadline and
Stop never abandons a claimed-but-unstarted job. The guard is released
immediately so other events (including 2-outlet ready stories) route at full
speed. Workers re-run the same fail-closed visibility gate before external
I/O, perform the bounded search (`corroborationActionDeadline` /
`corroborationSearchDeadline`) with the 25s deadline starting when the worker
actually begins and tied only to the worker pool/runtime lifetime context
(never the scheduling pass context), acquire the guard first, then create a
fresh bounded write context for the completion receipt/captures/outcome so a
live flush holding the guard cannot spend the write budget. Under the guard
they revalidate the event still exists and its generation still accepts
corroboration, ingest found search-discovered captures, record the search
outcome, and after releasing the guard re-trigger event resolution/routing
under a fresh runtime-scoped context so a 2-origin event opens or feeds
Texture without waiting an `eventFlushInterval`. A stale result for a
changed/settled generation is ignored or reconciled without adding members or
stories; an active `(eventID, generation)` is deferred rather than re-searched
or marked indeterminate. New file `internal/agentcore/paper_funnel.go` adds
lock-free atomic funnel counters (`PaperFunnelStats` /
`PaperFunnelTelemetryStats`) and one periodic `paper funnel:` summary line
(every 15 minutes, and only when at least one counter changed since the last
logged snapshot) for `captures`, `events_routed`, `two_outlet_ready`,
`corroboration_started`, `corroboration_found`, `texture_started`, and
`distinct_published`; zero DB writes. `events_routed` counts only acted
routing decisions, not repeated no-op in-flight waits; `two_outlet_ready`
counts events eligible for Texture open/feed separately from `texture_started`
(only when an open/feed actually dispatches); `distinct_published` tracks the
set of published story docIDs per boot so a new version of the same story is
not counted again. Runtime Start starts the funnel logger and Stop
cancels/joins the workers and logger via the existing wait group; no boot-time
search resumer or durable marker is added.
Why: Live Paper VM evidence on 2026-12-23 showed 3/3 corroboration searches
returned `new_origins=1` and unblocked events in 7-20s, but running the search
synchronously inside `routerGuard` stalled all other event routing (including
corroborated 2-outlet events) behind serial web searches. The paper funnel
line makes captures -> events -> 2-outlet ready -> corroboration -> Texture
starts -> distinct Law L9 publications observable in one periodic log line.
Proof: failure list and tests in
`internal/agentcore/paper_corroboration_worker_test.go`
(`TestCaptureRouterCorroborationSearchDoesNotBlockRouting`,
`TestCaptureRouterCorroborationDedupAndStaleGeneration`,
`TestCaptureRouterCorroborationUnblocksTextureAsynchronously`,
`TestCaptureRouterCorroborationVisibilityGate`,
`TestCaptureRouterCorroborationShutdownCancelsCleanly`,
`TestCaptureRouterCorroborationIgnoresSchedulingPassCancel`,
`TestCaptureRouterCorroborationWorkersDrainBacklogWithoutDeadlineLoss`,
`TestCaptureRouterCorroborationLongGuardWaitCommitsWithFreshWriteContext`,
`TestPaperFunnelCountersAndLine`, `TestPaperFunnelPeriodicLogger`) plus updated
existing capture-router/event-flush tests; `go build ./...`, the targeted
`go test -race ./internal/agentcore` run, `scripts/check-entries`,
`scripts/check-doc-standing`, and `scripts/check-guest-security-epoch` results
are recorded in the landing report. Not proved on staging or the live Paper VM:
the deployed search latency/routing improvement and live funnel lines remain to
be measured.
Replaced: synchronous `performCorroborationSearch` inside
`routeTouchedEventsLocked` holding `routerGuard` for the whole search, and no
paper throughput funnel telemetry.
Undo: revert the commit. The existing durable corroboration claims, attempt
receipts, learning records and router posteriors keep their deterministic ids;
a claim without a receipt is already handled as indeterminate/at-most-once by
the existing routing and recovery paths. No schema, tape migration or data
rewrite is introduced.
