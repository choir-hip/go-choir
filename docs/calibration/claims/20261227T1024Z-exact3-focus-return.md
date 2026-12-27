---
id: 20261227T1024Z-exact3-focus-return
recorded: 2026-12-27T10:24Z
who: lead
kind: experiment
p: 0.65
settle_by: 2026-12-30T12:00Z
evidence_source: Moto app-scoped traces and UI Automator focus on a fresh diagnostic APK
status: settled
settled: 2026-12-27T10:28Z
outcome: true
evidence: Moto PID 24294 restored selection 6, inserted Z as K26draZft, stayed unfocused after Tab and reverse reorder, one player start with position advancing. See docs/evidence/exact3-port-texture.md.
brier: 0.1225
---
If an editor was focused on entry to synchronous projection, was detached,
and returned as the same view with focus transferred to a non-editor
inside the remote panel, restoring the old selection before returning
should preserve the next typed character at offset six. A reorder after
the reader moves focus away must not reclaim it. Require playback advancing
with one start. This diagnostic does not assert IME composition survives.
