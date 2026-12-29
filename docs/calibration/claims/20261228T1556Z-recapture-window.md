---
id: 20261228T1556Z-recapture-window
recorded: 2026-12-28T15:56Z
who: lead
kind: experiment
p: 0.85
settle_by: 2026-12-30T15:56Z
evidence_source: Disposable PostgreSQL TestRecaptureBatchBoundary output for two scoped URLs at the configured sibling limit and one above
status: settled
settled: 2026-12-29T22:23Z
outcome: true
evidence: TestRecaptureBatchBoundary at d8a409890a against PostgreSQL 17 returned prior counts 0 and 1 at 20, then 1 and 1 at 21. See docs/problems/autopaper-linux-75-triplicate-2026-12-27.md
brier: 0.0225
---
With one prior capture per URL and 20 and 19 newer same-batch captures
respectively, filtering the current batch after the existing scoped query
will leave zero and one prior IDs. Requesting 21 rows will recover exactly
one correct prior ID per URL. A wrong prior ID or unexpected count fails.
This does not predict production frequency, eligibility or incident identity.
