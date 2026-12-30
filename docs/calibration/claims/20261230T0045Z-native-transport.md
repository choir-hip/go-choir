---
id: 20261230T0045Z-native-transport
recorded: 2026-12-30T00:45Z
who: lead
kind: experiment
p: 0.65
settle_by: 2027-01-02T00:45Z
evidence_source: First post-main Android device MediaSession trace while Autoradio is backgrounded on a live front story
status: settled
settled: 2026-12-30T01:39Z
outcome: true
evidence: First post-main python3 mobile/Autoradio3/check-android-transport.py at edfdb60f13 on the Moto G Stylus 5G reported the same story paused at 3380 ms, playing at 3382 ms and paused again at 5230 ms.
brier: 0.1225
---
A system Pause followed by Play on the backgrounded native preview
pauses and resumes the same programme without restarting the story.
