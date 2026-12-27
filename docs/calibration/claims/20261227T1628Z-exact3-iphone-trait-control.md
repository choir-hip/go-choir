---
id: 20261227T1628Z-exact3-iphone-trait-control
recorded: 2026-12-27T16:28Z
who: lead
kind: experiment
p: 0.85
settle_by: 2026-12-30T15:00Z
evidence_source: Port Live 22 physical iPhone layout log with local window trait override
status: settled
settled: 2026-12-27T16:55Z
outcome: false
evidence: Port Flow build 24 default launch logged trait UICTContentSizeCategoryS and control 15 pt, not .large/17 pt; the window traitOverrides launch crashed in flow1-console.log with NSInternalInconsistencyException (Can't return value for trait PreferredContentSizeCategory that has no override).
brier: 0.7225
---

Predict that a local window-level preferredContentSizeCategory override to
accessibility XXXL on the physical iPhone is effective: the module content
and window both report accessibilityExtraExtraExtraLarge, and a native
positive-control UILabel with adjustsFontForContentSizeCategory=true grows
from 17 pt to at least 40 pt. A default launch reports .large and keeps the
control at 17 pt. If the override does not reach the views, or the positive
control does not enlarge, the prediction is false. No device-wide text
setting is changed.
