---
id: 20261229T2243Z-recapture-live-source
recorded: 2026-12-29T22:43Z
who: lead
kind: experiment
p: 0.75
settle_by: 2026-12-30T22:43Z
evidence_source: TestPriorLiveSource exact identities on disposable PostgreSQL 17
status: settled
settled: 2026-12-29T22:45Z
outcome: true
evidence: PostgreSQL 17 TestPriorLiveSource passed at 922cee909, seven metadata checks with zero eligible in the prefix and sixteen with both scoped IDs in order across the full set
brier: 0.0625
---
After 41 newer indexed reports become private, invalid, tombstoned,
superseded, absent or move computers, limiting stale candidates first loses
both public priors. A scoped live join and strict label check before counting
eligible rows returns both in order and zero on another page.
