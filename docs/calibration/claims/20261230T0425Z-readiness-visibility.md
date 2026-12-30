---
id: 20261230T0425Z-readiness-visibility
recorded: 2026-12-30T04:25Z
who: lead
kind: diagnosis
p: 0.85
settle_by: 2026-12-31T04:25Z
evidence_source: TestCaptureReadinessVisibilityBoundary on disposable PostgreSQL with the producer code of 24c7023f25
status: settled
settled: 2026-12-30T04:26Z
outcome: true
evidence: Local disposable PostgreSQL TestCaptureReadinessVisibilityBoundary at 04:25:59 UTC saw 0 then 1 over the identical cutoff, with the production savepoint and a controlled clock. This lane claim predates the run but was not on main.
brier: 0.0225
---

A vector readiness observation held in an open transaction through an
edition cutoff is absent from the ready window during the transaction,
then appears after commit in a repeat of the same window ending before
commit. Using the observation clock as exact availability would leak
evidence into the earlier edition.
