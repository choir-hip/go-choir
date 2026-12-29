---
id: 20261229T2131Z-interruption-identities
recorded: 2026-12-29T21:31Z
who: lead
kind: experiment
p: 0.9
settle_by: 2026-12-30T21:31Z
evidence_source: TestCheckpointInterruptionIdentity against 8872d2ad8a
status: settled
settled: 2026-12-29T21:31Z
outcome: true
brier: 0.01
evidence: Both duplicate_record cases failed before the fix in TestCheckpointInterruptionIdentity at 8872d2ad8a.
---
Both indexed and legacy coverage accept a second key pointing to the first record ID before the correction.
