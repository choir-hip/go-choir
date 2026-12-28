---
id: 20261228T1120Z-linux-recapture
recorded: 2026-12-28T11:20Z
who: lead
kind: experiment
p: 0.95
settle_by: 2026-12-29T11:20Z
evidence_source: Offline seeded guest with the two pinned Linux article URLs and changed capture IDs in eventPrepareChunk
status: settled
settled: 2026-12-28T11:21Z
outcome: true
evidence: Two of two before and zero of two after, still directly matchable. See docs/evidence/linux-replay-20261228.log.
brier: 0.0025
---
After 243 newer eligible openings, neither of two simultaneous request
preparations will offer the original story, although it remains matchable by
ID. Before churn both preparations will include it. No judge or write race
is simulated. The narrow eligibility backfill cannot solve this case.
