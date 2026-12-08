---
id: 20261208T0949Z-the-gate-count-fix-lands-first-attempt
recorded: 2026-12-08T09:49Z
who: lead
kind: landing
p: 0.65
settle_by: 2026-12-09T12:00Z
evidence_source: the lane CI run of lane/gates-count on its rebased HEAD; the lander's log (land8.sh, one attempt); main's CI run
status: settled
settled: 2026-12-08T10:27Z
outcome: true
evidence: lane run 48033504947 green on 27100c2de; land-queue attempts 1, pushes 1, landed 1, set aside 0; main CI run 48037986567 green, Deploy to Staging (Node B) success, staging serves 27100c2de2
brier: 0.1225
---

The change that makes the gate runner's self-test count nix-tagged checks
independently (lane `gates-count`) has a green lane run, then lands on the
lander's single attempt without being set aside, and main's CI run on it is
green. This is the first landing under the new rule: land only after a
green lane run (problem record
landing-attempts-fail-because-the-gates-first-run-in-the-lander-2026-12-08).

False if the lane run is not green, the lander sets the lane aside, or
main's CI run fails.
