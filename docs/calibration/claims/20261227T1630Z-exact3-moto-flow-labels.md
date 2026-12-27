---
id: 20261227T1630Z-exact3-moto-flow-labels
recorded: 2026-12-27T16:30Z
who: lead
kind: experiment
p: 0.7
settle_by: 2026-12-30T15:00Z
evidence_source: Port Flow Moto release APK UI hierarchy, captures and swipe
status: settled
settled: 2026-12-27T16:55Z
outcome: true
evidence: Moto APK 6a395720cb427f96029a50c3684099d1967a91df8171bf33404837510826a343 process 18013 exposed shared title/body/captions/totals and both slider names, emitted 360/270 then 840, and one swipe exposed the lower plot at [68,917][993,1796] with bottom caption at [68,1985][1013,2170]. The first build's findTotal missed the combined KPI text and emitted nothing.
brier: 0.09
---

Predict that the shared Port Flow contract on the Moto release build with
its existing 1.15 system font scale shows the shared title, body, captions
and widget-emitted totals without clipping, exposes the shared text and
both slider names (from the shared X3WD label) in the accessibility
hierarchy, and that one upward swipe exposes the complete lower plot below
the longer shared text while both totals persist. A missing shared label,
unnamed slider, clipped panel or unreachable lower plot refutes. No device
setting is changed.
