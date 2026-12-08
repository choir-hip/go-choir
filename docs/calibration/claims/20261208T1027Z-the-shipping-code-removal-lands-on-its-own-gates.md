---
id: 20261208T1027Z-the-shipping-code-removal-lands-on-its-own-gates
recorded: 2026-12-08T10:27Z
who: lead
kind: landing
p: 0.6
settle_by: 2026-12-09T12:00Z
evidence_source: the lane CI run of lane/r1-remove-shipping on its rebased HEAD; the lander's log (land8-own.sh, one attempt, gates staged from the lane's reviewed commit); main's CI run and staging deploy; a search of origin/main for internal/stateship, cmd/stateship, internal/handoff, internal/homeswitch and scripts/home-state-move; the deploy log's refresh plan
status: settled
settled: 2026-12-08T11:12Z
outcome: true
evidence: lane run 48040018586 green on 58c082c53; land-queue attempts 1, pushes 1, landed 1, set aside 0; main CI run 48045373212 green, Deploy to Staging (Node B) success, staging and the site both on 58c082c53e; origin/main holds 0 files under internal/stateship, cmd/stateship, internal/handoff, internal/homeswitch and scripts/home-state-move; deploy log 'Skipping active computer refresh; ordinary guest image and autoputer runtime package unchanged'
brier: 0.16
---

The removal of the retired shipping, handoff and switch-model code (lane
`r1-remove-shipping`, second try) has a green lane run, lands on one
lander attempt that stages the gate list from the lane's own reviewed
commit (the lane deletes gated scripts, so main's list cannot pass it),
deploys green, leaves none of the removed paths on main, and refreshes no
computer.

False if the lane run is not green, the lander sets the lane aside, the
deploy is not green, a removed path remains on main, or the deploy
refreshes a computer.
