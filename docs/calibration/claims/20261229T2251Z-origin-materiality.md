---
id: 20261229T2251Z-origin-materiality
recorded: 2026-12-29T22:51Z
who: lead
kind: experiment
p: 0.9
settle_by: 2026-12-30T22:51Z
evidence_source: TestOriginMateriality routing action on eight controlled views
status: settled
settled: 2026-12-29T22:53Z
outcome: true
evidence: TestOriginMateriality at fd6bb786e observed four quiet known-origin cases and four feed new-origin cases across both orders and titles
brier: 0.01
---
For an existing story with two counted origins, toggling an incoming title
between a correction and a repeat will leave the action unchanged. Changing
the attributed origin from known to new will switch quiet to feed in both
orders. This tests one branch with injected memberships and dispositions.
