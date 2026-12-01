---
id: 20261201T2145Z-actions-lander-lands-and-main-deploys
recorded: 2026-12-01T21:45Z
who: lead
kind: landing
p: 0.6
settle_by: 2026-12-02T12:00Z
evidence_source: scripts/land-queue --wait-staging actions-lander (exit code); the CI run on main for the landed commit (every job, the deploy jobs included, under the stated contents-read permission) and the deployed commit on staging
status: open
---

The Actions lander (lane actions-lander, one commit) lands on the first
attempt of the old lander, and the run on main for that commit is green with
the staging deploy completing, with no follow-up fix needed to the workflow.
False if the landing needs a second attempt, if any main-only job fails
under the new permission line, or if a fix commit to the workflow follows
before the next landing.
