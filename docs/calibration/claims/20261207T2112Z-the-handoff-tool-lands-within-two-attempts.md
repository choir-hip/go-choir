---
id: 20261207T2112Z-the-handoff-tool-lands-within-two-attempts
recorded: 2026-12-07T21:12Z
who: lead
kind: landing
p: 0.55
settle_by: 2026-12-08T04:00Z
evidence_source: the lander's log for lane handoff-h1; main's CI run for the landed commit; the staging deploy's result
status: settled
settled: 2026-12-07T22:05Z
outcome: true
evidence: the lander pushed 346121a91 on its first attempt (attempts 1, set aside 0); main's CI run 47927552174 passed and the staging deploy succeeded; the deploy did not restart the proxy, which still answers as the earlier release, as the lander reported (the tool is run by nothing deployed)
brier: 0.203
---

The handoff file's library and tool (lane handoff-h1) land on main within
two attempts of the lander, and main's CI run and the staging deploy for
the landed commit are green, by the settle time.

This is a claim about the landing only. The tool is not run by anything
deployed yet, so there is no deployed effect to claim; its first real use
is the home state move, which has its own claim when it is ready.

False if the lander sets the lane aside more than once, main's CI or the
deploy is red, or it has not landed by the settle time. Known: both seats
accept; the lane's package suites pass; the last four landings needed more
than one attempt (gates stalling on evaluation checks under load, and once
a stale branch). Not known: whether the lane's CI run is green (its only
red job so far is an intermittent data race in another package, recorded
separately, at about one run in 500 locally); whether the race fires again
in main's run.
