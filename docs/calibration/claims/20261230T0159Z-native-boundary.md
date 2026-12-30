---
id: 20261230T0159Z-native-boundary
recorded: 2026-12-30T01:59Z
who: lead
kind: experiment
p: 0.65
settle_by: 2027-01-02T02:00Z
evidence_source: First post-main Moto G Stylus foreground MediaSession poll across a natural change of title in the native preview at edfdb60f13
status: settled
settled: 2026-12-30T02:04Z
outcome: true
evidence: Moto title poll on the edfdb60f13 preview measured 1019 ms on the first advance, with PLAYING at 1860 ms, absent at 20924 ms and the next title playing at 21775 ms. See docs/evidence/k26-ui-perf-2026-12-29.md.
brier: 0.1225
---
The interval between the last playing observation of the first story and
the first playing observation of the next is over 500 ms. Poll at 100 ms
plus adb overhead. Count only a natural advance without manual transport.
