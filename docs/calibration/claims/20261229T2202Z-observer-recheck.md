---
id: 20261229T2202Z-observer-recheck
recorded: 2026-12-29T22:02Z
who: lead
kind: experiment
p: 0.9
settle_by: 2026-12-30T22:02Z
evidence_source: PostgreSQL and scheduler regression tests at 0e1311fdc
status: settled
settled: 2026-12-29T22:04Z
outcome: true
brier: 0.01
evidence: TestPaperObservationClockParity, TestPaperObservationIndexIndependent and TestPaperObservationRunSlotDelayedGuestDriftAndBlockedMutations all failed before correction at 0e1311fdc.
---
The old query disagrees with the Go reader for accepted noncanonical timestamps and a missed scheduled edition carries a delayed backlog.
