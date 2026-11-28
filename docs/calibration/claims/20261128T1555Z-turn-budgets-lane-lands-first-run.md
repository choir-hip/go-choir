---
id: 20261128T1555Z-turn-budgets-lane-lands-first-run
recorded: 2026-11-28T15:55Z
who: lead
kind: landing
p: 0.85
settle_by: 2026-11-28T19:00Z
evidence_source: scripts/land-queue --wait-staging turn-budgets: its exit code, the CI run and the staging commit
status: settled
settled: 2026-11-28T16:13Z
outcome: true
evidence: scripts/land-queue --wait-staging turn-budgets exited 0 on its first attempt; it pushed 7108e9194, CI for that commit passed (598 s) and staging served it
brier: 0.0225
---
Lane `turn-budgets` (one commit: Exact's turn budgets for the radio's hold and write and for sign-out, a test, and two corrections to the proof script) lands on its first run of the landing queue: gates and shared-code tests pass, CI is green and staging serves the commit. The change is seven lines of app code; the doubt is a gate I did not run by hand or a flaky CI job.
