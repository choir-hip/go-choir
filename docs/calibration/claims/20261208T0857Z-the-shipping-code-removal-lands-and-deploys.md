---
id: 20261208T0857Z-the-shipping-code-removal-lands-and-deploys
recorded: 2026-12-08T08:57Z
who: lead
kind: landing
p: 0.6
settle_by: 2026-12-09T12:00Z
evidence_source: the lander's log for lane r1-remove-shipping; main's CI run and the staging deploy; then a search of origin/main for internal/stateship, cmd/stateship, internal/handoff, internal/homeswitch and scripts/home-state-move, and the deploy log's refresh plan (no computer refreshed)
status: settled
settled: 2026-12-08T09:22Z
outcome: false
evidence: the lander set lane r1-remove-shipping aside on attempt 1 at the gates step (land-queue "set aside: r1-remove-shipping (failed step: gates)"): scripts/selftest-gates-runner still counted nine nix-tagged gate lines (got 8), and the three deleted gate scripts were still listed because land stages scripts/gates from origin/main, not from the lane
brier: 0.36
---

The removal of the retired shipping, handoff and switch-model code (lane
`r1-remove-shipping`) lands in one run of the lander without being set
aside, deploys green, leaves none of the removed paths on main, and
refreshes no computer (its guest content digest is unchanged).

False if the lander sets the lane aside, the deploy is not green, a removed
path is still on main, or the deploy refreshes computers.
