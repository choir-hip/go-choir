---
id: 20261201T2300Z-first-landing-through-actions-verify
recorded: 2026-12-01T23:00Z
who: lead
kind: landing
p: 0.65
settle_by: 2026-12-02T12:00Z
evidence_source: scripts/land-queue --wait-staging flaky-bodycap with no --verify flag (exit code and its log: the candidate branch name, the run id, the required-jobs verdict); the CI run on main for the landed commit
status: settled
settled: 2026-12-01T23:25Z
outcome: false
evidence: scripts/land-queue exited 1 with "scripts/land refused (reason=actions)"; candidate run 46758940296 finished, then the lander refused with a false "different .github/ci-required-jobs" because land-queue does not stage the table for the land it runs; nothing pushed, the candidate branch was kept and deleted by hand.
brier: 0.4225
---

The first landing through the new default (lane flaky-bodycap, a tests-only
Go change) lands on its first attempt: the lander pushes a land-verify
candidate, the run is green with every required job, the commit reaches
main, the candidate branch is deleted, and main's run is green. False on a
second attempt, an unknown exit, a leftover candidate branch, or any use of
a --verify fallback.
