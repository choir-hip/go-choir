---
id: 20261230T1147Z-live-newsroom
recorded: 2026-12-30T11:47Z
who: codex
kind: experiment
p: 0.7
settle_by: 2026-12-31T12:00Z
evidence_source: uncached Go race test exit status for TestLiveNewsroom
status: settled
settled: 2026-12-30T11:57Z
outcome: true
evidence: Nix Go 1.26.10 go test -race -count=1 ./internal/agentcore including TestLiveNewsroom exited 0 in 8.386s
brier: 0.09
---
The local Story to Beat to Front flow will pass under the race detector, including an export retry and a duplicate publication acknowledgement.
