---
id: 20261228T1556Z-recapture-window
recorded: 2026-12-28T15:56Z
who: lead
kind: experiment
p: 0.85
settle_by: 2026-12-30T15:56Z
evidence_source: Disposable PostgreSQL TestRecaptureBatchBoundary output for two scoped URLs at the configured sibling limit and one above
status: settled
settled: 2026-12-28T17:11Z
outcome: true
evidence: docs/evidence/recapture-window-20261228.log records zero and one prior IDs at 20, then one each at 21.
brier: 0.0225
---
With one prior capture per URL and 20 and 19 newer same-batch captures
respectively, filtering the current batch after the existing scoped query
will leave zero and one prior IDs. Requesting 21 rows will recover exactly
one correct prior ID per URL. A wrong prior ID or unexpected count fails.
This does not predict production frequency, eligibility or incident identity.
