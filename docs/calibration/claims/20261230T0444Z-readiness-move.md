---
id: 20261230T0444Z-readiness-move
recorded: 2026-12-30T04:44Z
who: lead
kind: diagnosis
p: 0.85
settle_by: 2026-12-31T04:44Z
evidence_source: TestCaptureReadinessMove on disposable PostgreSQL with e3be7d2bbc producer code
status: open
---

After PutObject moves an observed capture to another computer, a query
scoped to the new computer returns zero records instead of a single
capture with missing readiness.
