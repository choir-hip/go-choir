---
id: 20261231T2120Z-front-ranking-inputs
recorded: 2026-12-31T21:20Z
who: codex
kind: experiment
p: 0.8
settle_by: 2026-12-31T22:20Z
evidence_source: local PostgreSQL fixture counts in TestFrontRankingInputs
status: settled
settled: 2026-12-31T21:22Z
outcome: true
evidence: TestFrontRankingInputs passed in the uncached PostgreSQL platform run (17.020s), asserting 0, 4 and 2 placements in order.
brier: 0.04
---
Two canonical categories selecting the same two stories will yield four
placements, then two after the newest Harbor version becomes private,
despite a published Front and subbeat also selecting stories.
