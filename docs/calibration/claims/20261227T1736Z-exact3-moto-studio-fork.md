---
id: 20261227T1736Z-exact3-moto-studio-fork
recorded: 2026-12-27T17:36Z
who: lead
kind: experiment
p: 0.5
settle_by: 2026-12-30T15:00Z
evidence_source: Studio carrier Moto release APK hierarchy logs, captures and fixture server state
status: settled
settled: 2026-12-27T19:10Z
outcome: true
evidence: Moto release APK 3ad6dbb74ad424a799a16af72da6ac4a804b8b6016e30649226e324b9383f70c, app data cleared, one install. Real adb taps/text input/swipes edited title, lede and caption (caption kept a test-harness prefix because 80 backspaces did not clear all 93 chars) and toggled Chart first/Compact; Save fork logged titleProp 89 ms after tap start and stateApplied at 143 ms, fork base v1, upstream v1; cross-owner 403; rejection kept fork; upstream v2 left fork base v1 and submit stale_base; merge base v2 kept fork title with upstream v2 lede/caption; approval made upstream v3; offline reverse removal edited and saved locally on ECONNREFUSED, force-stop/relaunch restored Moto offline fork and tried sync offline, reconnect Refresh synced branch base v2 upstream v3; SeekBar swipe moved Containers waiting 270 to 630.
brier: 0.25
---

Predict the same shared Exact Studio contract on Moto with real touches and
adb text input can edit the article Texture and Save fork visibly without a
rebuild; upstream stays unchanged for other clients; cross-owner write is
refused; rejection retains the fork; upstream v2 makes unmerged submit stale;
explicit merge then submit and author approval advances upstream; an offline
edit survives force-stop and relaunch and syncs after reconnect; unrelated
capture/plot interaction remains usable. Any wrong visible update, owner
breach, stale overwrite or offline loss refutes this run.
