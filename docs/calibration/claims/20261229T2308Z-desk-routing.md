---
id: 20261229T2308Z-desk-routing
recorded: 2026-12-29T23:08Z
who: lead
kind: experiment
p: 0.8
settle_by: 2026-12-30T23:08Z
evidence_source: Uncached newsroom and replay command tests with cross-topic and withheld-nomination controls
status: settled
settled: 2026-12-29T23:13Z
outcome: true
evidence: Three original failures in TestDeskRouting at acb664b57, then uncached newsroom and command suites passed, ordinary articles and editions identical in replay comparison
brier: 0.04
---
The old replay loses changed same-URL evidence, mislinks a shared report
and admits an unselected correction. The updated replay will reject all
three failure modes while retaining shared investigation, deterministic
order, identical repost suppression and ordinary edition replay.
