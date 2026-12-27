---
id: 20261227T1151Z-exact3-cell-migration
recorded: 2026-12-27T11:51Z
who: lead
kind: experiment
p: 0.85
settle_by: 2026-12-30T12:00Z
evidence_source: Pinned Exact host FFI projections after adding an unrelated first cell
status: settled
settled: 2026-12-27T11:52Z
outcome: true
evidence: Inserted Other remained 11 on remount with days at index one. Old slot replay changed Other to 7. Different message reset to 3 and 11. See docs/evidence/exact3-port-texture.md.
brier: 0.0225
---
Insert a numeric cell before days in B. With no application replay,
the same message will show seven days at the new index and 630. Changing
message identity in the same arena will instead start at three and 270.
Writing seven to index zero will change the inserted field.
