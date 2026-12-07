---
id: 20261206T2352Z-service-start-lands-and-node-a-keeps-its-six-computers
recorded: 2026-12-06T23:52Z
who: lead
kind: landing
p: 0.55
settle_by: 2026-12-07T10:00Z
evidence_source: GitHub Actions and both hosts after the deploy - the service start commit (service contract station S2b) reaches main at the lander's first attempt, with no gate or test the change adds or touches failing in the lander's verification or in CI; CI on main green; staging serves it; Node B's five services active; Node A's site controller active after the follow, its log showing six computers re-adopted and no service record acted on, with six taps and six VM processes once the deploy's refresh has finished
status: settled
settled: 2026-12-07T01:26Z
outcome: false
brier: 0.3025
evidence: the lander set the change aside three times and pushed nothing; each time the narrowed local gates stalled for 1800 s on a nix evaluation check (test-home-role-eval.py twice, test-guest-digest-closure-eval.sh once) while the Mac was swapping under twelve builders; the lane's own CI run 47718275118 was green; no code defect was found
---

Service start (S2b) lands. The four service routes on a site become real, but home has no catalog and sends none, so nothing starts; the site controller's reconcile, which this change edits, re-adopts Node A's six computers exactly as before.

It is false if the lander sets the change aside, if a gate or test the change adds or touches fails in the lander's verification or in CI, if Node A's controller does not come up or does not re-adopt all six computers, or if either host's services are not active afterwards.

Why 0.55: accepted by seat 1 at its second review and by seat 2 at its fourth, and the vmctl suite passed under the race detector on the final tree; but the builder's full gates run never ran clean on the final commit (main moved under it), the change edits Reconcile and the shared bind on the path every computer start takes, and half of today's landings of this kind lost their first attempt.
