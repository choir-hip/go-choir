---
id: 20261224T0355Z-desk-prompt-cleanup-lane-ci-green
recorded: 2026-12-24T03:55Z
who: builder (DeepSeek v4.1 Flash via OpenCode)
kind: landing
p: 0.8
settle_by: 2026-12-24T12:00Z
evidence_source: the GitHub Actions lane CI run on lane/prompt-cleanup for the pushed head SHA (gh run list --branch lane/prompt-cleanup --commit <pushed sha>)
status: settled
settled: 2026-12-24T04:36Z
outcome: true
evidence: lane CI run 51507865389 on 38672f5ff, the reviewed head of lane/prompt-cleanup, no failed job. The first pushed commit, 31f2e2e49, never got a full run (51504159791 was superseded and cancelled), and the head also carried two other changes.
brier: 0.04
---
The GitHub Actions lane CI run for the pushed commit finishes green: every
attempted job passes, including the `internal/runtimeprompts` and
`internal/promptstore` suites and the new per-desk choir-verb prompt test, and
no required job fails. A run that cannot be read, or any failed job, is false.
