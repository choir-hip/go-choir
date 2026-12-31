---
id: 20261230T2050Z-k23-c1-s3-guest-cold-packs
recorded: 2026-12-30T20:50Z
who: codex
kind: landing
p: 0.75
settle_by: 2027-01-03T20:50Z
evidence_source: GitHub Actions lane run for the guest pack commit
status: settled
settled: 2026-12-31T04:55Z
outcome: true
evidence: Train 4 lane CI passed both internal/coldpack and cmd/choir-cold-tier suites; live Node B choir-cold-tier guest-packs exported and read-back verified real canary pack da13e213781068d3f10f0cbd631ef91f665be4d2ed7d2c27807f39db92eced02 (5,000 choir.source_ref rows, 9.73:1 zstd).
brier: 0.0625
---
The first lane CI exercising the guest pack and cold-tier command suites
will pass both, including verified restore and corruption refusal.
