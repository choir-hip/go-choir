---
id: 20261228T2151Z-field-resize
recorded: 2026-12-28T21:51Z
who: lead
kind: experiment
p: 0.75
settle_by: 2026-12-29T21:51Z
evidence_source: Browser field measurements at the first layout after changing the parent width
status: settled
settled: 2026-12-28T21:55Z
outcome: true
evidence: docs/evidence/exact3-clean-journey-2026-12-27/field-size-20261228.log
brier: 0.0625
---

On 44ed9869ca changing the card width before the observer fires
will leave the contour more than 10 px away from its intended extent
in both Chromium and WebKit.
