---
id: 20261207T2210Z-the-status-race-fix-lands-within-two-attempts
recorded: 2026-12-07T22:10Z
who: lead
kind: landing
p: 0.65
settle_by: 2026-12-08T05:00Z
evidence_source: the lane run of lane/vmctl-race; the lander's log; main's CI run for the landed commit including its race detector jobs; the staging deploy's result
status: open
---

The fix for the data race in the site controller's status read (lane
vmctl-race) lands on main within two attempts of the lander, and main's
CI run (its race detector jobs among them) and the staging deploy for the
landed commit are green, by the settle time.

This is a claim about the landing only. The race fired about once in 500
runs, so one green run does not show it gone; what shows that is the two
new tests, which failed four times in four under the race detector before
the fix by the builder's account, and pass in CI's race jobs after it.

False if the lander sets the lane aside more than once, main's CI or the
deploy is red, or it has not landed by the settle time. Known: both seats
accept the final candidate; the handoff tool landed on the first attempt
an hour ago with the same lander settings. Not known: whether the new
tests behave under CI's race shards as they did on the Mac; whether
another intermittent test fires.
