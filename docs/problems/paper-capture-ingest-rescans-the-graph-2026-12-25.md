# Capture ingest rescans the whole world model for every capture (2026-12-25)

Standing: built | kind: happened | settled-by: a 30 s CPU profile of the live Paper after the deploy, with `runWMCaptureIngestBatch` below 15% of samples.

Mutation class: orange.

## Problem

A 30 s CPU profile of the live Paper (2026-12-25 02:35Z, 2.1 cores in use)
puts `agentcore.runWMCaptureIngestBatch` at 38% of all CPU: 28% in
`neighborhoodFiltered`, 21% in `effectiveEventGeometryIndexed`, much of it
sorting. The heap profile holds 337 MB in `(*Snapshot).clone`.

## Cause

`stageCaptureIngest` asked for each capture's neighbourhood by computing the
geometry (entity set, sort, attached-source walk) of every collision-target
event in the scope, then classified each neighbour by recomputing that event's
source view twice to four times. A batch of N captures did N scans.

Clone CPU is mostly not ingest's: two read-only Texture-frame callers (the
capture trust budget and the frame context) made 89% of it.

## Change

One region index per batch (`internal/worldmachine/region_index.go`), and a
shared immutable snapshot for the two read-only callers.

## Remaining error

- Not measured live.
- A batch still copies the snapshot once, and a capture query with a vector
  still scans every event (live captures carry none).
- Seen and kept as it was: a capture whose source and backing are committed but
  whose read event is not replaces its own outcome event with an empty one in
  the batch's working snapshot (not in the store). `stageCaptureIngest`,
  `openedOutcome`.
- Not addressed: the decoded cache itself (about 300 MB of strings), and
  `StoryRelatedAndPredictions`, which still scans.
