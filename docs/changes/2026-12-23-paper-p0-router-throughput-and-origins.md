---
date: 2026-12-23
title: Paper Capture Router throughput, active-story budget, and capture-score queue coalescing
class: orange
---
What: In `internal/agentcore/capture_router.go`, `park` and `attach_quiet`
forecast+outcome learning pairs are batched into one inbox commit per batch
(one SQLite transaction and one projection-tape append instead of 2N commits),
using in-memory incremental posterior updates before the commit; fresh event
generations skip the write-pool terminal-outcome read; member capture
dispositions are prefetched concurrently across the pass and passed into the
existing `evaluateCaptureRoute` logic; `open`/`feed`/`search_1source` still
write their forecast before acting and their outcome after. In
`internal/agentcore/event_layer.go`, `idx.mu` is released across the Jev call
and retry backoff; event and story questions drop the duplicate `choices`
array (the vendor schema and `intake_labels` use `criteria` keys); handle
legends are shorter while `eventDefinition` stays verbatim in every question;
`eventPrepareChunk` reserves budget for held stories by dropping unmapped peer
noise, capture summaries, then weakest candidates until at least one story
fits, and splits by captures only when the vendor 64k request limit refuses
even one story question; per-capture unmapped peer metadata candidates are
bounded to `eventPeerChoices`. In `internal/agentcore/wm_capture.go`, pending
score jobs for the same owner/computer/run/scorer coalesce items up to
`wmCaptureMaxScorePerCall`, so `read_capture` bursts create jobs per run, not
per read.

Why: [Live Paper throughput bottlenecks and health stalls](../problems/paper-throughput-bottlenecks-and-health-stalls-2026-12-23.md):
on 2026-12-23 the live Paper VM routed 88 events in 26.3 minutes
(`route_ms=1579977`) through per-event store/tape commits while the 99.5 GiB
store was stalled; a flush logged `stories_offered=0 stories_left_out=60` with
`vector_unmapped=700` and `jev_ms=440027`; 162/237 events had `origins=0` and
59/237 had `origins=1` parked `not_promising`; and Texture `read_capture`
bursts kept filling the 64-slot score queue. Investigation showed the 162
`origins=0` events are social/Mastodon/Bluesky/Hacker News/Choir leads that
Law L9 correctly rejects (237 social + 15 HN of 354 boot captures), and the 59
`origins=1` `not_promising` events are research reads (`web:read`, 79 captures)
with no scheduled origin (their story matches were also starved by the
stories_offered=0 defect); valid scheduled external captures (22 `rss:` + 1
`official:`) remained correctly searchable. No Law L9 weakening or provenance
reclassification was made.

Proof: failure-first tests in `internal/agentcore/paper_p0_router_throughput_test.go`
(`TestEventStoryBudgetReservedWhenChunkFillsRequest`,
`TestEventLayerIndexReadableDuringJevCall`,
`TestCaptureRouterBatchesParkLearningCommits`,
`TestCaptureRouterOriginAndScheduledClassification`,
`TestWMCaptureReadBurstCoalescesScoreJobsWithoutDrops`) failed on the prior
code (stories_offered=0; eventSummary blocked on idx.mu; 48 inbox commits for
24 parks; 35 score drops in a 100-read burst) and pass now. Existing story and
request tests were updated for the vendor-budget split/story-in-every-call
contract (`TestStoryClusterStoriesRideWithEveryCall`) and criteria-keyed
options. `go build ./...`, `go test -race ./internal/agentcore -run
'TestEvent|TestCaptureRouter|TestStoryMatch|TestProvenance|TestWorldMachineCaptureScore'`
(184.3s) and `-race` over the WM capture and new tests (41.2s) pass. Not proved
on staging or the live Paper VM; the deployed `route_ms` and stories_offered
remain to be measured.

Replaced: one `CommitInboxRecords` call per learning record (two per parked
event), a write-pool terminal-outcome point read for every fresh event
generation, sequential per-member disposition reads, duplicate `choices`
option lists and long repeated question legends, zero story-budget
reservation, per-capture unbounded unmapped-neighbour metadata candidates, and
one score job per `read_capture` call.

Undo: revert the commit. Learning records remain the same deterministic
per-decision records; the router recomputes the same decisions from the
existing store/learning fold. No schema, tape migration, or data rewrite is
introduced.
