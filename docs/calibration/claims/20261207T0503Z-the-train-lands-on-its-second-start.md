---
id: 20261207T0503Z-the-train-lands-on-its-second-start
recorded: 2026-12-07T05:03Z
who: lead
kind: landing
p: 0.6
settle_by: 2026-12-07T09:00Z
evidence_source: the lander's log for lane train-1; main's CI run and the staging deploy; staging's build commit; Node A's follow; a publication on the public front route dated after the deploy
status: settled
settled: 2026-12-07T06:05Z
outcome: true
evidence: the lander's report - pushed ed876a61f, main's CI run 47758611811 green, the staging deploy job succeeded at 06:01:03 UTC and staging's build header reads ed876a61f. Node A's follow record reads ed876a61f with five guest processes. The paper's console shows its boot at 06:00:47 UTC and the public front route shows publications at 06:03:52 and 06:04:03 UTC. (The lander's own first try in this start refused because a run was in progress on main, and it tried again by itself; nothing was set aside.)
brier: 0.160
---

The same five changes, with one test-only commit on top that makes the
state paths check count what the guest's source filter counts, land on the
lander's next attempt: main's CI is green, staging serves the new commit,
Node A follows it and keeps its computers, and the paper publishes a story
after the deploy's refresh, read on the public front route.

False if this attempt is set aside or fails, a commit is dropped, or no
story is published within 45 minutes of the paper's refresh. Known: 68 of
the 69 local checks passed on the first attempt and the 69th passes with
the fix. Not known: the five changes' Go suites have not run together, and
the Mac's load makes the local checks slow enough that the lander may fall
back to a candidate run.
