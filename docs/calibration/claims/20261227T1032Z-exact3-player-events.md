---
id: 20261227T1032Z-exact3-player-events
recorded: 2026-12-27T10:32Z
who: lead
kind: experiment
p: 0.60
settle_by: 2026-12-30T12:00Z
evidence_source: Physical Moto UI Automator, action requests and MediaPlayer events
status: settled
settled: 2026-12-27T10:36Z
outcome: true
evidence: Six Moto UI Automator captures matched the player trace. Tap at 4314 ms promoted reopening. Final queue absent, Playback ended visible, missing asset showed failure with zero starts. See docs/evidence/exact3-port-texture.md.
brier: 0.16
---
Tap an X3RS action on the phone during the intro to promote reopening.
Require reopening to play next, one start per asset, and a visible ended
state with no remaining track rows after the last completion. A separate
missing resource must show failure without claiming it is playing.
