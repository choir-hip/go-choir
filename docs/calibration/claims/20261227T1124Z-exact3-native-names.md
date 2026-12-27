---
id: 20261227T1124Z-exact3-native-names
recorded: 2026-12-27T11:24Z
who: lead
kind: experiment
p: 0.85
settle_by: 2026-12-30T12:00Z
evidence_source: Moto UI Automator and physical iPhone UISlider properties after mounting the same labelled frame
status: settled
settled: 2026-12-27T11:34Z
outcome: true
evidence: PID 14455 reported two nil UISlider labels and PID 7757 exposed two unnamed SeekBars. Both showed 360 and 270. See docs/evidence/exact3-port-texture.md.
brier: 0.0225
---
Both native hosts will mount the 215-byte frame at 360 and the comparison
at 270 but neither will expose Original days on the first slider without
native assignment. Require both controls present and no name on the second.
