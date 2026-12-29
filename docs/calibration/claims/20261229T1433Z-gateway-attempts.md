---
id: 20261229T1433Z-gateway-attempts
recorded: 2026-12-29T14:33Z
who: codex
kind: experiment
p: 0.75
settle_by: 2026-12-30T14:33Z
evidence_source: count of local HTTP stub hits versus terminal dispatch rows in TestAttemptJev
status: settled
settled: 2026-12-29T14:36Z
outcome: true
evidence: TestAttemptJev passed at 14:36Z with two RoundTrip hits, two dispatched outcomes and one held refusal
brier: 0.0625
---
A Jev success followed by an account 402 and a held call yields two stub
hits and exactly two dispatched terminal rows plus one local refusal.
