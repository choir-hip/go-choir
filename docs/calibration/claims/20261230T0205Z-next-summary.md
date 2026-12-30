---
id: 20261230T0205Z-next-summary
recorded: 2026-12-30T02:05Z
who: lead
kind: experiment
p: 0.7
settle_by: 2027-01-02T02:05Z
evidence_source: First post-main --advance run of check-android-transport.py on Moto G Stylus 5G with the landed APK and a cold activity launch
status: settled
settled: 2026-12-30T02:21Z
outcome: true
evidence: First post-main python3 mobile/Autoradio3/check-android-transport.py --advance on Moto G Stylus 5G at b70f7950d1 measured 170 ms with zero unreadable session polls after a cold activity launch.
brier: 0.09
---
With Autoradio visible and a differently titled second story, the first
automatic change of playing title has an observed interval under 500 ms.
The test uses the same 100 ms sleep plus adb overhead as the baseline.
