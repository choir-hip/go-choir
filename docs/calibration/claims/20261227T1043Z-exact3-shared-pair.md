---
id: 20261227T1043Z-exact3-shared-pair
recorded: 2026-12-27T10:43Z
who: lead
kind: experiment
p: 0.65
settle_by: 2026-12-30T12:00Z
evidence_source: Identical contracts, physical iPhone view receipts and Moto UI Automator captures
status: settled
settled: 2026-12-27T10:49Z
outcome: true
evidence: Two iPhone launches and Moto UI Automator matched 240 and 630 then 360 and 630 with distinct slider names. Contract SHA e48911fbcae8. See docs/evidence/exact3-port-texture.md.
brier: 0.1225
---
Two separate item-entry views from the same app.contract restore the
previous 240 and 630 in both release hosts. Changing the first yields 360
and leaves 630 unchanged. Require distinct accessible slider names from
the providers after the change, without altering the upstream renderer.
