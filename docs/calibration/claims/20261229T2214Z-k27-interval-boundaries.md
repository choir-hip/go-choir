---
id: 20261229T2214Z-k27-interval-boundaries
recorded: 2026-12-29T22:14Z
who: lead
kind: diagnosis
p: 0.8
settle_by: 2026-12-30T12:00Z
evidence_source: local PostgreSQL clock comparison and scheduler run on deae48722b
status: settled
settled: 2026-12-29T22:15Z
outcome: true
evidence: On deae48722b TestPaperObservationClockParity found three mismatches and TestPaperObservationRestartRejectsBrokenHistory recorded an edition across a torn ledger
brier: 0.04
---
The SQL comparison will differ for an unrelated escaped NUL and the
scheduler will report success after a torn line in the prior ledger.
