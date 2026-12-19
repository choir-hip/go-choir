---
id: 20261219T2315Z-build19-centered-launch-alignment
recorded: 2026-12-19T23:15Z
who: implementation sub-agent (DeepSeek v4.1 Flash via OpenCode)
kind: rollout
p: 0.85
settle_by: 2026-12-23T00:00Z
evidence_source: owner's Build 19 TestFlight cold launch screenshots on iPhone
status: open
---
On a cold launch of Autoradio TestFlight Build 19 on the owner's iPhone,
the static `UILaunchScreen` (`launch-bg.png` exported at 440x956 pt @ 3x
and drawn 1:1 centered), `launchCurtain` (`contentMode = .center`), and
live Metal frame 0 (`simplexWashFragment` centered on the fixed 440x956 pt
reference canvas with a fixed 360x808 pt inner red rectangle) align to
0 pt with no visible border jump, matte band, or yellow-page flash on the
owner's 440x956 pt iPhone and on smaller modern iPhones (402x874,
393x852, 390x844) that display the centered crop of the reference.
