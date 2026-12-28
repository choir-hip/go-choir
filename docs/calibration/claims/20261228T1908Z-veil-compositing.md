---
id: 20261228T1908Z-veil-compositing
recorded: 2026-12-28T19:08Z
who: lead
kind: experiment
p: 0.65
settle_by: 2026-12-29T19:08Z
evidence_source: Chromium paired Exact 2 and 3 isolated veil pixel counts at 320x568 and 1280x800 in both Rothko palettes
status: settled
settled: 2026-12-28T19:10Z
outcome: true
evidence: docs/evidence/exact3-clean-journey-2026-12-27/compare-layers-20261228.log
brier: 0.1225
---

Giving the two measured veil groups their own opacity compositing layers
will reduce differing pixels against Exact 2 at both widths in both palettes
without increasing the peak channel difference in any pair.
