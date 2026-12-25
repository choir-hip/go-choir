---
date: 2026-12-25
title: capture ingest indexes the world model once per batch instead of scanning it for every capture
class: orange
---
What: `IngestCapturesBatch` builds one region index per batch: event geometry
and collision text computed once, entity and tag postings, attached sources by
entity, each kept right as the batch writes. The capture trust budget and the
Texture frame context read a shared immutable snapshot (`SharedSnapshot`)
instead of a copy each; a later write copies it once.

Why: capture ingest was 38% of the live Paper's CPU, and clones held 337 MB of
heap. Record:
[the problem](../problems/paper-capture-ingest-rescans-the-graph-2026-12-25.md).

Proof: not proved live. Results for 4 batches on a dense graph are identical to
golden results recorded from 3d3bfc2a8
(`TestIngestCapturesBatchGoldenEquivalence`); after each of 600 writes the
index answers as a full scan does
(`TestRegionIndexMatchesFullScanAfterEveryWrite`). Staging 25 captures on a
2,000-event graph (minimum of 12 alternating runs, loaded Mac): 79 to 28 ms,
63 to 18 MB, 340k to 166k allocations. One capture: 3.9 to 4.0 ms, unchanged.

Replaced: a full neighbourhood scan per capture; a snapshot copy per read-only
frame reader.

Undo: revert the commit.
