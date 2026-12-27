---
id: 20261227T1541Z-exact3-iphone-outer-swap
recorded: 2026-12-27T15:41Z
who: lead
kind: experiment
p: 0.6
settle_by: 2026-12-30T15:00Z
evidence_source: Port Live 19 physical iPhone host traces and in-window captures
status: settled
settled: 2026-12-27T15:47Z
outcome: true
evidence: Port Live 19 processes 14952, 14958 and 14960 in docs/evidence/exact3-port-texture.md passed the distinct-node hold and release check.
brier: 0.16
---

Across three fresh processes hold an old 199 point size callback until
the replacement module submits its own measurement. Release the old
work through the existing guards. Predict no old post, two successful
current posts and final heights 336 and 336 with totals 360 and 270.
Wrong geometry, leaked post or a missing replacement refutes. A run
without a verified replacement and delayed callback cannot prove isolation.
