---
id: 20261206T2250Z-the-service-supervisor-lands-and-acts-on-nothing
recorded: 2026-12-06T22:50Z
who: lead
kind: landing
p: 0.5
settle_by: 2026-12-07T10:00Z
evidence_source: GitHub Actions and both hosts after the deploy - the supervisor commit (service contract station S5a2) reaches main at the lander's first attempt, with no gate or test the change adds or touches failing in the lander's verification or in CI; CI on main green; staging serves it; Node B's five services active; in the ten minutes after home's controller starts it logs no service instruction sent to a site and holds no placement row of kind service; Node A's site controller active with six taps and six VM processes
status: settled
settled: 2026-12-06T23:40Z
outcome: true
brier: 0.25
evidence: landed at the lander's first attempt as c1b700836, no gate or test failing in its verification; CI on main green, Deploy to Staging succeeded, staging serves it; Node B's five services active; home's controller started 23:25:13 UTC, logged "service catalog: status=unset entries=0" and "service placer: catalog reading is unset: no service action", and by 23:36 had logged no service instruction and held no placement row of kind service; Node A followed to c1b700836, re-adopted six computers, and after the deploy's refresh held six taps and six VM processes with no service call in its log
---

The supervisor (S5a2) lands. With no catalog on home it ticks every 30 seconds and does nothing: no placement, no call to a site, and both hosts look the same after the deploy as before.

It is false if the lander sets the change aside, if a gate or test the change adds or touches fails in the lander's verification or in CI, if home sends any service instruction or holds a service row afterwards, or if either host's controller is not active with its computers.

Why 0.5: seat 2 accepted it at the third review and the Go suites passed in sequence; but the builder's full gates run never finished (a nix evaluation check stalled under machine load), two landings today were set aside by a gate their builders had not run, and this is the first change that runs a loop on home on every tick.
