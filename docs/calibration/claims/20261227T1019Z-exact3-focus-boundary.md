---
id: 20261227T1019Z-exact3-focus-boundary
recorded: 2026-12-27T10:19Z
who: lead
kind: experiment
p: 0.65
settle_by: 2026-12-30T12:00Z
evidence_source: Android UI Automator focus and exact text after live screen changes on Moto, paired with Rust session log
status: settled
settled: 2026-12-27T10:21Z
outcome: true
evidence: Moto PID 22697 UI Automator showed K26draft focused after a title delta and nested row addition, then unfocused with text intact after reorder. Additional insertion above also lost focus.
brier: 0.1225
---
In one Android showcase process place the scratchpad before a stable queue
container. A queue text slot delta and a new skeleton adding a nested queue
row should each preserve input focus and typed text. A subsequent root
reorder moving the same scratchpad should lose focus but retain the text.
Require visible queue updates in all cases. A missing update is no pass.
