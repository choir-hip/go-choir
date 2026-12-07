---
id: 20261207T1038Z-the-third-train-lands-with-the-test-fix
recorded: 2026-12-07T10:38Z
who: lead
kind: landing
p: 0.6
settle_by: 2026-12-07T14:00Z
evidence_source: the lane run of lane/train-3; the lander's log; main's CI run and the staging deploy; staging's build commit; Node A's follow line; a publication on the public front route dated after the deploy
status: open
---

The third train, with the placement test's fixture fixed, lands on main on
the lander's next attempt, the deploy succeeds, Node A follows to the same
commit with its computers running, and the paper publishes a story within
45 minutes of its refresh.

False if the lander sets the lane aside again, CI or the deploy is red,
Node A does not reach the commit, or no story is published in that time.
Known: the train's own content passed a whole lane run once; the placement
test passed 100 times under the race detector after the fix. Not known:
whether the phone shared-code test that timed out on a slow runner does so
again (it is not fixed), and how the host module's change to the home
host's own file behaves in a real switch on Node B.
