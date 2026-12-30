---
id: 20261229T2332Z-native-radio
recorded: 2026-12-29T23:32Z
who: lead
kind: experiment
p: 0.6
settle_by: 2027-01-01T23:32Z
evidence_source: First clean post-main native check on the published mobile stage for both Exact hosts
status: settled
settled: 2026-12-30T00:33Z
outcome: true
evidence: First post-main bash mobile/Autoradio3/check-mobile.sh on 04ed1eba5e passed both device families, exact check ios, exact check android and four Contract tests. The built simulator plist declares UIDeviceFamily [1,2].
brier: 0.16
---
The same staged Autoradio mobile Contract passes exact check ios and
exact check android and declares iPhone and iPad support.
