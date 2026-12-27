---
id: 20261227T1211Z-exact3-size-delivery
recorded: 2026-12-27T12:11Z
who: lead
kind: experiment
p: 0.75
settle_by: 2026-12-30T12:00Z
evidence_source: Physical Moto JNI measurement verdicts and UI Automator for two module views
status: settled
settled: 2026-12-27T12:13Z
outcome: true
evidence: Moto JNI revision 1 generation 1 accepted node 4 and declined node 5 at equal size. UI Automator comparison height 3 px.
brier: 0.0625
---
The first pair of equal reports will target different nodes at the same
revision. Android JNI will accept the first and decline the second, leaving
the comparison at minimum height. A Boolean refusal alone cannot distinguish
a stale target from a scene in flight.
