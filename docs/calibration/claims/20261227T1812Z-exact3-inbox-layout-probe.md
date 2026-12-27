---
id: 20261227T1812Z-exact3-inbox-layout-probe
recorded: 2026-12-27T18:12Z
who: lead
kind: experiment
p: 0.65
settle_by: 2026-12-30T15:00Z
evidence_source: Disposable inbox layout fixture logs, screenshots and fixture server state on Web, iPhone and Moto
status: settled
settled: 2026-12-27T18:25Z
outcome: true
evidence: Separate disposable fixture (no persistence, branch model or app shell) polled /probe/layout and changed v1->v2->v3 above a focused Draft message input while a real tone played: Web AudioContext running 1 start/0 destroy, DOM title position 1643->2243->5392 ms, input value/focus/caret preserved; iPhone AVAudioPlayer isPlaying=true ticks throughout, UITextField first responder value/caret preserved; Moto MediaPlayer isPlaying=true duration 4000 elapsed 59s->73s with mpPos advancing, EditText text/sel preserved. A 5 s delayed layout request killed before response produced poll errors/timeouts on all three without losing draft/focus/playback; reconnect delivered layout v3 with the same state. iPhone used programmatic shared controls, Moto real adb touches/text; fixture row overflowed Stop tone on Moto and uiautomator could not get idle during continuous playback (provider log/screenshots used). Note the claim file was entered after the directed probe ran, so p=0.65 is not a true precommit.
brier: 0.1225
---

Predict a minimal disposable inbox fixture on Web, iPhone and Moto can receive
an incoming layout change (server-delivered v1 to v2 to v3, inserting rows above
the composer) while an unsent draft input is focused and real audio tone
playback is running, and preserve the draft text, focused input/caret and
continuous playback with no restart or stop. Also predict interrupting a
delayed layout request before its network response does not clear draft, focus
or playback, and reconnecting delivers the layout with that state still
preserved. Any lost/truncated draft, lost focus/caret, playback stop/restart,
or clear-on-failed-request refutes the fixture claim. Clearly label playback as
real audio, not a counter/mock; no persistence protocol or branch model.
