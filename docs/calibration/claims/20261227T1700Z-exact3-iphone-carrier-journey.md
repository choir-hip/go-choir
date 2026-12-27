---
id: 20261227T1700Z-exact3-iphone-carrier-journey
recorded: 2026-12-27T17:00Z
who: lead
kind: experiment
p: 0.55
settle_by: 2026-12-30T15:00Z
evidence_source: Port Carrier fresh iPhone release build log, captures and shared controls
status: settled
settled: 2026-12-27T18:20Z
outcome: true
evidence: Port Carrier 1.0.3 build 26 (framework 3eeabdde17756e153db1c2d98947e5157c06fdc42300c731d02e4c24c48f973f, unsigned IPA e270c6912dea261594a3e06adc328873e708cebc07e89155577e127c749d4218) PID 15195 then 15210: fresh fetch 360/270; server stopped move to 7 days saved 840; shared Refresh button fetched 239B B at 7 days 630; 36B bad frame rejected rc=-4 kept 630; move to 8 days 720; offline relaunch restored label rev 239B 27ca467b days 8 total 720, status Offline, then move to 9 days 810. Shared controls driven programmatically.
brier: 0.2025
---

Predict one fresh iPhone release build of the integrated carrier, with the
shared contract's Refresh button and status text and the same compiled
shared Texture frames served over local HTTP:
1. Fresh launch fetches A and shows 360/270 with live status.
2. With the server stopped, a slider change to 7 days shows 840, updates
   shared text and saves the accepted frame with days 7.
3. After serving B and pressing the shared Refresh control, B mounts without
   a rebuild at 7 days -> 630 and shared text updates.
4. A truncated B frame is rejected with 630 retained, and the next move to
   8 days yields 720.
5. After terminating and relaunching offline, the saved B frame restores at
   8 days -> 720 with its slider still interactive.
The shared controls are driven programmatically (not finger touches). Any
transport failure, wrong total, lost state on rejection or restart, or an
unusable control refutes.
