---
id: 20261227T1108Z-exact3-provider-churn
recorded: 2026-12-27T11:08Z
who: lead
kind: experiment
p: 0.65
settle_by: 2026-12-30T12:00Z
evidence_source: Fresh package scoped Moto logs and fixture connection counts
status: settled
settled: 2026-12-27T11:10Z
outcome: false
evidence: Moto PID 2654 created and mounted one instance per key with one initial read each. No destruction before mount. The earlier extra reads did not reproduce.
brier: 0.4225
---
With unchanged constructor fetch policy and no taps, duplicate first
reads correspond to two physical provider instances per key, one destroyed
before mounting, and one successful initial mount per key.
