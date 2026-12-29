---
id: 20261228T1141Z-reuse-growth
recorded: 2026-12-28T11:41Z
who: lead
kind: experiment
p: 0.75
settle_by: 2026-12-29T11:41Z
evidence_source: Uncached TestResearchDeltaGrowth doubling 32 to 64 requests
status: settled
settled: 2026-12-28T11:42Z
outcome: true
evidence: TestResearchDeltaGrowth before the fix recorded 145211 and 537195 bytes, ratio 3.699.
brier: 0.0625
---
On the current offline adapter the first 64 serialized deltas cost more than
three times the first 32 for repeated fixed-width requests to a sufficient run.
