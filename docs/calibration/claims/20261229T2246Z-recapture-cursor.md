---
id: 20261229T2246Z-recapture-cursor
recorded: 2026-12-29T22:46Z
who: lead
kind: experiment
p: 0.7
settle_by: 2026-12-30T22:46Z
evidence_source: TestPriorCursor PostgreSQL 17 repeatable read cursor with concurrent arrival
status: settled
settled: 2026-12-29T22:47Z
outcome: true
evidence: TestPriorCursor at 2a817f59d with PostgreSQL 17 returned 2 of 17 unique IDs then 3 of 18 on a new snapshot with the late capture first
brier: 0.09
---
Fetching three candidates at a time from one cursor will recover both
earlier scoped IDs exactly once despite tied and missing clocks, a changed
canonical URL, stale entries and an arrival committed after the first fetch.
A fresh query must see the arrival. Fail on any oversized page or mismatch.
