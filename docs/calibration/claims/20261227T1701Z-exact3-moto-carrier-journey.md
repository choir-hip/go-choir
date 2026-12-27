---
id: 20261227T1701Z-exact3-moto-carrier-journey
recorded: 2026-12-27T17:01Z
who: lead
kind: experiment
p: 0.6
settle_by: 2026-12-30T15:00Z
evidence_source: Port Carrier fresh Moto release APK hierarchy logs, captures and touches
status: settled
settled: 2026-12-27T18:20Z
outcome: true
evidence: Moto APK d9740492414612a3e79886e0c696b6a39132ea934b33bd8e1f5661d7d52868a5 PID 21765 then 22414: fresh 360/270; reverse removed and real slider swipe to 7 days saved 840; reverse restored, real tap on shared Refresh article fetched 239B B at 7 days 630; 36B bad frame refresh rejected rc=-4 kept 630; real swipe to 8 days 720; Home/resume same PID 720; reverse removed force-stop relaunch restored rev 239B days 8 total 720, Offline, comparison 270; another real swipe to 9 days 810. Server saw only the six online requests.
brier: 0.16
---

Predict one fresh Moto release build of the same shared carrier and
compiled shared Texture frames, with real adb touches:
1. Fresh launch fetches A and shows 360/270 with shared status and slider
   names in the hierarchy.
2. With adb reverse removed, a real slider swipe to 7 days shows 840,
   updates shared text and saves the frame with days 7.
3. After restoring the reverse and serving B, tapping the shared Refresh
   article button mounts B without a rebuild at 7 days -> 630.
4. Serving the truncated B frame and tapping Refresh is rejected, retains
   630 and leaves interaction working; a swipe to 8 days gives 720.
5. Home and return keeps the same process and 720; force-stop with the
   reverse removed and relaunch restores the saved B frame at 8 days -> 720,
   the shared totals show 720/270, and another swipe still changes it.
Any wrong total, lost save, stale rejection, broken control or lost state
after restart refutes. No device settings are changed.
