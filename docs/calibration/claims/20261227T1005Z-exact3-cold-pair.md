---
id: 20261227T1005Z-exact3-cold-pair
recorded: 2026-12-27T10:05Z
who: lead
kind: experiment
p: 0.65
settle_by: 2026-12-30T12:00Z
evidence_source: Physical Moto release app screenshots, process IDs and adb reverse mappings
status: settled
settled: 2026-12-27T10:15Z
outcome: true
evidence: Fresh physical processes with both fixture endpoints stopped restored 240 and 630, then 360 and 630. See docs/evidence/exact3-port-texture.md for the platform-specific receipts.
brier: 0.1225
---
In two independent fixture documents using the same cell name days, save
the original at two days (240) and corrected at seven (630). Remove their
transport and force-stop the app. A fresh process should show both values
and charts, and changing the first to three should give 360 without
changing the second. A missing chart, swapped value or reset fails.
