---
id: 20261201T2145Z-actions-lander-lands-and-main-deploys
recorded: 2026-12-01T21:45Z
who: lead
kind: landing
p: 0.6
settle_by: 2026-12-02T12:00Z
evidence_source: scripts/land-queue --wait-staging actions-lander (exit code); the CI run on main for the landed commit (every job, the deploy jobs included, under the stated contents-read permission) and the deployed commit on staging
status: settled
settled: 2026-12-01T22:20Z
outcome: false
evidence: scripts/land-queue attempt 1 exited 1 (failed step suites; ModuleNotFoundError yaml on the build VM, nothing pushed); a second run with --local pushed d1277498b; CI run 46750037566 on main green, deploy to staging success, staging serves d1277498b. False on the first-attempt term only.
brier: 0.36
---

The Actions lander (lane actions-lander, one commit) lands on the first
attempt of the old lander, and the run on main for that commit is green with
the staging deploy completing, with no follow-up fix needed to the workflow.
False if the landing needs a second attempt, if any main-only job fails
under the new permission line, or if a fix commit to the workflow follows
before the next landing.
