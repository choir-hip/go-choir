---
id: 20261224T0634Z-source-set-drain-names-one-dominant-cause
recorded: 2026-12-24T06:34Z
who: lead (Opus 5.6, resource efficiency)
kind: diagnosis
p: 0.75
settle_by: 2026-12-26T12:00Z
evidence_source: the first "drain stopped=" line on the live Paper console after the boot that first runs this change
status: settled
settled: 2026-12-24T09:20Z
outcome: true
evidence: Paper console 2026-12-24 09:16:35Z, first line after the 08:55Z boot on 70f48c9d3: drain stopped=barren passes=20 scanned=3464 retired=0 spared=ref_field_created_at_subsecond:2462,ref_field_created_at:1002. None retired; the subsecond reason alone holds 71.1%, and created_at in both forms 100%.
brier: 0.0625
---
That line shows fewer than 5% of the scanned revisions retired, and one spare
reason holding at least 70% of the spared ones. More retired than that means
the loop was the defect and not a check that refuses production rows.
