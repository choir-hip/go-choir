---
id: 20261229T1446Z-relay-attempts
recorded: 2026-12-29T14:46Z
who: codex
kind: experiment
p: 0.75
settle_by: 2026-12-30T14:46Z
evidence_source: local relay harness request and usage counters in TestAttemptRelay
status: settled
settled: 2026-12-29T14:50Z
outcome: true
evidence: TestAttemptRelay counted three requests, three terminal rows, two usage successes and 33 charged tokens in the disposable harness
brier: 0.0625
---
Three stub Messages dispatches including a 429 produce three terminal records
and the existing usage snapshot still counts exactly two successful requests.
