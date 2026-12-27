---
id: 20261227T1113Z-exact3-iphone-cycle
recorded: 2026-12-27T11:13Z
who: lead
kind: experiment
p: 0.65
settle_by: 2026-12-30T12:00Z
evidence_source: Port Live iPhone process receipts, rendered labels and fixture logs
status: settled
settled: 2026-12-27T11:19Z
outcome: true
evidence: Port Live build 4 PIDs 14403 and 14409 passed all labels, including 630 after rejection and cold restore then 720 with comparison 270. See docs/evidence/exact3-port-texture.md.
brier: 0.1225
---
With an empty snapshot namespace, the shared Android layout on iPhone
will show 360 and 270, retain 840 after failed refresh, accept B at 630,
reject truncated B, restore 630 and 270 in a new process without fetching
and allow the first slider to reach 720 while the second stays at 270.
