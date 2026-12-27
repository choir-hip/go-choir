---
id: 20261227T1100Z-exact3-moto-cycle
recorded: 2026-12-27T11:00Z
who: lead
kind: experiment
p: 0.65
settle_by: 2026-12-30T12:00Z
evidence_source: Fresh Moto package, transport log, UI Automator and process IDs
status: settled
settled: 2026-12-27T11:08Z
outcome: true
evidence: Moto PID 887 then 1786. Seven UI checks passed including refusal at 630 and offline input at 720. Separate request-count assertion failed on duplicate initial reads. See docs/evidence/exact3-port-texture.md.
brier: 0.1225
---
In one direct release install with empty cache, fetch A, move to seven
days offline, see 840 after failed refresh, receive B at 630 without
rebuilding, reject a malformed frame and retain 630 after background,
kill and disconnected relaunch. Require a second unchanged chart,
distinct slider names and interactive offline input after restore.
