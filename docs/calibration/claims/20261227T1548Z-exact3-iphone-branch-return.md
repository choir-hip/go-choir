---
id: 20261227T1548Z-exact3-iphone-branch-return
recorded: 2026-12-27T15:48Z
who: lead
kind: experiment
p: 0.6
settle_by: 2026-12-30T15:00Z
evidence_source: Port Live 20 physical iPhone host callbacks and final view captures
status: settled
settled: 2026-12-27T15:53Z
outcome: false
evidence: Port Live 20 in docs/evidence/exact3-port-texture.md returned as 65537 generation 2 in all three joint processes. One released early.
brier: 0.36
---

Across three launches change the comparison branch and return to
the original branch. Predict node sequence 4, 5, 6, 5. Hold the first
5 measurement (199 points) until the second 5 submits 336 points.
Expect only 4, 6 and the returning 5 to post, all successfully. Both
final charts must show 360 and 270 respectively at height 336. A fresh
ID instead of reuse refutes the sequence and leaves isolation on reuse
open. Missing receipts stay open.
