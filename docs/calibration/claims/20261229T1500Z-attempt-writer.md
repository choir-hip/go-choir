---
id: 20261229T1500Z-attempt-writer
recorded: 2026-12-29T15:00Z
who: codex
kind: experiment
p: 0.75
settle_by: 2026-12-30T15:00Z
evidence_source: TestAttemptBlockedWriter stub calls and writer bounds during a deterministic sink stall
status: settled
settled: 2026-12-29T15:02Z
outcome: true
evidence: TestAttemptBlockedWriter passed under -race with three RoundTrip hits before release, six offered rows, nonzero loss and a rejected close
brier: 0.0625
---
Three Jev stub calls finish before diagnostic storage is released. The writer
with a two-row queue reports lost rows and cannot certify a clean close.
