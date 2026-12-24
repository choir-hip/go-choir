---
id: 20261224T0355Z-desk-prompt-cleanup-lane-ci-green
recorded: 2026-12-24T03:55Z
who: builder (DeepSeek v4.1 Flash via OpenCode)
kind: landing
p: 0.8
settle_by: 2026-12-24T12:00Z
evidence_source: the GitHub Actions lane CI run on lane/prompt-cleanup for the pushed head SHA (gh run list --branch lane/prompt-cleanup --commit <pushed sha>)
status: open
---
The GitHub Actions lane CI run for the pushed commit finishes green: every
attempted job passes, including the `internal/runtimeprompts` and
`internal/promptstore` suites and the new per-desk choir-verb prompt test, and
no required job fails. A run that cannot be read, or any failed job, is false.
