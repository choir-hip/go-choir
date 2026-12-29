---
id: 20261229T1504Z-stream-failures
recorded: 2026-12-29T15:04Z
who: provider worker
kind: diagnosis
p: 0.9
settle_by: 2026-12-29T17:00Z
evidence_source: count of failing TestStreamFailureMetadata subtests on a6edccdaab95 with offline fixtures
status: settled
settled: 2026-12-29T15:06Z
outcome: true
evidence: go test -count=1 ./internal/provider -run ^TestStreamFailure on a6edccdaab95 with fixtures failed all 12 metadata subtests and the OpenCode dispatch test
brier: 0.01
---
At least one case per wire format will either return success or discard reported metadata on stream failure.
