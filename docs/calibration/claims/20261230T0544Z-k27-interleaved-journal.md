---
id: 20261230T0544Z-k27-interleaved-journal
recorded: 2026-12-30T05:44Z
who: lead
kind: experiment
p: 0.8
settle_by: 2026-12-31T05:44Z
evidence_source: independent lane CI for internal/gatewayusage including TestClosedHostWindow
status: open
---

A closed host journal with two computers interleaving admission and retry
rows will yield exactly two dispatches for the requested computer. Losing a
foreign row or switching computer mid-call will return no partial output.
