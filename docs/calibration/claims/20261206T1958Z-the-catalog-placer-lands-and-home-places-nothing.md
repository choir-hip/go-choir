---
id: 20261206T1958Z-the-catalog-placer-lands-and-home-places-nothing
recorded: 2026-12-06T19:58Z
who: lead
kind: landing
p: 0.55
settle_by: 2026-12-07T08:00Z
evidence_source: GitHub Actions and both hosts after the deploy - the catalog placer commit (service contract station S5a1) reaches main at the lander's first attempt, with no gate or test the change adds or touches failing in the lander's verification or in CI; CI on main green; staging serves it; Node B's controller, proxy, gateway and auth active; Node B's placements table holds no row of kind service; Node A's site controller active with six taps and six VM processes
status: settled
settled: 2026-12-06T22:50Z
outcome: false
brier: 0.3025
evidence: the lander set the change aside at its first attempt: scripts/check-test-hang-guards.sh failed on an unbounded channel receive in internal/vmctl/service_placer_test.go, a test this change carries (the receive came with a race fix moved into the commit after review; the full gates had not been run on it). After the receive was bounded it landed at one attempt as 2848aa3a8: CI run 47711242345 green, Deploy to Staging succeeded, staging serves it; Node B's five services active, home logs "service catalog: status=unset entries=0" and holds no placement row of kind service; Node A followed, controller active, six taps and six VM processes. The host half held; the landing half did not
---

The catalog placer (S5a1) lands. No catalog file exists on home, so home reads nothing, places no service and signs no service call, and both hosts look the same after the deploy as before.

It is false if the lander sets the change aside, if a gate or test the change adds or touches fails in the lander's verification or in CI, if either host's controller is not active with its computers after the deploy, or if a service placement row exists on home afterwards.

Why 0.55: seat 2 accepted it at its second review and the vmctl suite passed under the race detector at this commit; but the builder never ran the whole gates script, the commit was rebased across the fence landing and needed two test fixes afterwards, and the last landing I sent (state shipping) was set aside by a gate its builder had not run.
