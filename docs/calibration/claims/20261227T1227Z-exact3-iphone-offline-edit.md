---
id: 20261227T1227Z-exact3-iphone-offline-edit
recorded: 2026-12-27T12:27Z
who: lead
kind: experiment
p: 0.70
settle_by: 2026-12-30T12:00Z
evidence_source: Port Live protected snapshots and iPhone receipts across three processes
status: settled
settled: 2026-12-27T12:35Z
outcome: true
evidence: Port Live 10 process 14557 saved 720, 14561 restored 720 and changed to 810, 14562 restored 810. Comparison 270 throughout. Label state only. KPI absent in captures.
brier: 0.09
---
After A, disconnect, B and a malformed revision, a local valueChanged
to eight days survives a server-off cold restart at 720. A further change
to nine survives a second restart at 810. Comparison stays at 270.
