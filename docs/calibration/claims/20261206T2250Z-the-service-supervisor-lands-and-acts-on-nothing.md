---
id: 20261206T2250Z-the-service-supervisor-lands-and-acts-on-nothing
recorded: 2026-12-06T22:50Z
who: lead
kind: landing
p: 0.5
settle_by: 2026-12-07T10:00Z
evidence_source: GitHub Actions and both hosts after the deploy - the supervisor commit (service contract station S5a2) reaches main at the lander's first attempt, with no gate or test the change adds or touches failing in the lander's verification or in CI; CI on main green; staging serves it; Node B's five services active; in the ten minutes after home's controller starts it logs no service instruction sent to a site and holds no placement row of kind service; Node A's site controller active with six taps and six VM processes
status: open
---

The supervisor (S5a2) lands. With no catalog on home it ticks every 30 seconds and does nothing: no placement, no call to a site, and both hosts look the same after the deploy as before.

It is false if the lander sets the change aside, if a gate or test the change adds or touches fails in the lander's verification or in CI, if home sends any service instruction or holds a service row afterwards, or if either host's controller is not active with its computers.

Why 0.5: seat 2 accepted it at the third review and the Go suites passed in sequence; but the builder's full gates run never finished (a nix evaluation check stalled under machine load), two landings today were set aside by a gate their builders had not run, and this is the first change that runs a loop on home on every tick.
