---
id: 20261228T1426Z-cold-story-handles
recorded: 2026-12-28T14:26Z
who: lead
kind: experiment
p: 0.7
settle_by: 2026-12-29T14:26Z
evidence_source: Disposable agentcore replay using EventMembershipOf, CaptureDispositionOf and eventPrepareChunk after both load windows turn over
status: settled
settled: 2026-12-28T16:23Z
outcome: true
evidence: docs/evidence/cold-handles-20261228.log shows 3000 cold mappings, no seed mappings, two recoveries and one unchanged control.
brier: 0.09
---
After 243 newer story openings and 3,000 newer event memberships,
both supplied Linux capture IDs will be absent from a cold membership
index. Direct scoped reads from those IDs will still put the original
eligible opening into two independently packed 60-choice requests.
A mismatched URL will leave the story map unchanged. Fail on any
missing recovery, changed negative control, split or eligibility bypass.
This assumes sibling IDs as input and does not predict discovery or merging.
