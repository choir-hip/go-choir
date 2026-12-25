---
id: 20261225T0306Z-ingest-leaves-the-paper-profile
recorded: 2026-12-25T03:06Z
who: worldmodel-ingest-cpu builder
kind: performance
p: 0.55
settle_by: 2026-12-27T00:00Z
evidence_source: a 30 s CPU profile of the live Paper taken after this change is deployed, read with go tool pprof -top -cum
status: open
---
In a 30 s CPU profile of the live Paper taken after the deploy, while captures
are arriving, agentcore.runWMCaptureIngestBatch is below 15% of samples (38% at
2026-12-25 02:35Z). The batch sizes on the live Paper are not measured, and a
batch of one capture gains little. The local benchmark gain at 25 captures is
2.8x, which would put the share near 14%.
