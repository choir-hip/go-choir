---
id: 20261227T1225Z-exact3-offline-edit
recorded: 2026-12-27T12:25Z
who: lead
kind: experiment
p: 0.7
settle_by: 2026-12-30T12:00Z
evidence_source: Fresh Moto installation followed by UI Automator, process identities, fixture server and captures
status: settled
settled: 2026-12-27T12:31Z
outcome: true
evidence: Moto processes 17471, 18084 and 18237 restored 720 then 810 with 270 unchanged. See docs/evidence/exact3-port-texture.md#offline-edits-across-two-restarts.
brier: 0.09
---
After a network revision and a rejected frame, an offline touch change
to eight days survives background and cold restart at 720 without another
Refresh. The comparison stays 270. Both sliders remain named. A second
offline edit also survives another cold restart.
