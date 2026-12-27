---
id: 20261227T1021Z-exact3-focus-audio
recorded: 2026-12-27T10:21Z
who: lead
kind: experiment
p: 0.6
settle_by: 2026-12-30T12:00Z
evidence_source: Android physical diagnostic UI Automator and app-scoped Android playback, attachment and selection traces
status: settled
settled: 2026-12-27T10:24Z
outcome: false
evidence: Moto PID 23453 editor 30047193 detached and reattached at selection 6. Android focused Overview. The null-focus guard declined restoration. Playback advanced 15064 to 15582 ms with one start.
brier: 0.36
---
In a disposable Android showcase host, move the focused note during a
muted spoken fixture. Expect detach and reattach, the same editor regaining
focus and selection synchronously on return from refresh, and advancing
MediaPlayer position with one start. A second reorder while unfocused must
not take focus. No claim of gap-free audible output or background service.
