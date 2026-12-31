---
id: 20261230T2225Z-k27-newsroom-host-projection-reader
recorded: 2026-12-30T22:25Z
who: codex
kind: landing
p: 0.70
settle_by: 2027-01-02T22:25Z
evidence_source: GitHub Actions on the landing SHA and live Paper Beat and Front run ledgers and choir.front_edition
status: settled
settled: 2026-12-31T04:55Z
outcome: true
evidence: Train 6 (848ac0e1b1) passed required CI; on deployed Paper, beat:news consumed publications and committed beat-news-658b9d3e33a075c0ad5d9b96 through beat-news-990b5d04583b96c8290253d5 (6 stories), and front:front ordered nominations into edition-2026-12-30-front-1, edition-2026-12-31-utc-06 (6 stories), and edition-2026-12-31-utc-07 with zero wrong-reader refusals.
brier: 0.09
---
The landing passes required CI. On the deployed Paper, a Beat consumes
publication records, advances its cursor and nominates a story that Front
orders in a new choir.front_edition. Trace the publication pin through both
runs and verify no wrong-reader refusal on those projections.
