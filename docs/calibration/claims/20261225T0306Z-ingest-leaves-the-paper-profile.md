---
id: 20261225T0306Z-ingest-leaves-the-paper-profile
recorded: 2026-12-25T03:06Z
who: worldmodel-ingest-cpu builder
kind: performance
p: 0.55
settle_by: 2026-12-27T00:00Z
evidence_source: a 30 s CPU profile of the live Paper taken after this change is deployed, read with go tool pprof -top -cum
status: settled
settled: 2026-12-25T07:03Z
outcome: false
evidence: the 30 s CPU profile of the live Paper at 2026-12-25T06:50Z on 066591769 (boot minute 11, 63.33 s of samples), read with go tool pprof, has runWMCaptureIngestBatch at 28.03% cumulative (17.75 s), against the claimed under 15% and the 38% baseline. Follow-up: detectEmergentBeatsIndexed and Snapshot.clone.
brier: 0.3025
---
In a 30 s CPU profile of the live Paper taken after the deploy, while captures
are arriving, agentcore.runWMCaptureIngestBatch is below 15% of samples (38% at
2026-12-25 02:35Z). The batch sizes on the live Paper are not measured, and a
batch of one capture gains little. The local benchmark gain at 25 captures is
2.8x, which would put the share near 14%.
