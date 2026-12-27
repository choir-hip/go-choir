---
id: 20261227T0843Z-exact3-stock-mobile-widget
recorded: 2026-12-27T08:43Z
who: lead
kind: experiment
p: 0.25
settle_by: 2027-01-03T12:00Z
evidence_source: Recorded physical iPhone and Android release-build sessions with binary hashes, input frames, observed chart and offline slider output, compared with the upstream demo controls
status: open
---
At f120c7b3c7 both ordinary Exact 3 release builds can mount the fetched port
widget, drag to seven days offline (840), and display revision B on reconnect
without rebuilding, custom native mounting code or the Choir adapter. A
reproducible stock-host failure on either OS with a working same-device
control settles false. Missing devices or signing alone leave this untested.
A successful custom binding is valuable separately and cannot settle true.
