---
id: 20261227T1216Z-exact3-staggered-size
recorded: 2026-12-27T12:16Z
who: lead
kind: experiment
p: 0.65
settle_by: 2026-12-30T12:00Z
evidence_source: Physical Moto JNI verdicts and UI Automator after a forced settlement boundary
status: settled
settled: 2026-12-27T12:19Z
outcome: true
evidence: Both Moto processes 15337 and 15548 passed stale and wrong-generation refusals, fresh measurement and ordered bounds. See docs/evidence/exact3-port-texture.md#measurement-after-settlement.
brier: 0.1225
---
Hold the original comparison report until article settlement. Expect the
old revision and a synthetic wrong-generation control to be refused. A
fresh same-size measurement of the attached comparison with host dedup
disabled will then be accepted and show 270 below 810 and Other 11 on
two launches. This does not exercise actual replacement.
