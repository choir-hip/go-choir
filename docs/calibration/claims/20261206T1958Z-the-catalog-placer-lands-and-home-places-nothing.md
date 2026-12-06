---
id: 20261206T1958Z-the-catalog-placer-lands-and-home-places-nothing
recorded: 2026-12-06T19:58Z
who: lead
kind: landing
p: 0.55
settle_by: 2026-12-07T08:00Z
evidence_source: GitHub Actions and both hosts after the deploy - the catalog placer commit (service contract station S5a1) reaches main at the lander's first attempt, with no gate or test the change adds or touches failing in the lander's verification or in CI; CI on main green; staging serves it; Node B's controller, proxy, gateway and auth active; Node B's placements table holds no row of kind service; Node A's site controller active with six taps and six VM processes
status: open
---

The catalog placer (S5a1) lands. No catalog file exists on home, so home reads nothing, places no service and signs no service call, and both hosts look the same after the deploy as before.

It is false if the lander sets the change aside, if a gate or test the change adds or touches fails in the lander's verification or in CI, if either host's controller is not active with its computers after the deploy, or if a service placement row exists on home afterwards.

Why 0.55: seat 2 accepted it at its second review and the vmctl suite passed under the race detector at this commit; but the builder never ran the whole gates script, the commit was rebased across the fence landing and needed two test fixes afterwards, and the last landing I sent (state shipping) was set aside by a gate its builder had not run.
