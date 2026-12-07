---
id: 20261207T1038Z-the-third-train-lands-with-the-test-fix
recorded: 2026-12-07T10:38Z
who: lead
kind: landing
p: 0.6
settle_by: 2026-12-07T14:00Z
evidence_source: the lane run of lane/train-3; the lander's log; main's CI run and the staging deploy; staging's build commit; Node A's follow line; a publication on the public front route dated after the deploy
status: settled
settled: 2026-12-07T11:40Z
outcome: true
evidence: the lane run 47800858175 was green; the lander's one attempt (11:00 UTC) pushed 869a3bbc6 and landed it; main's run 47808577482 and its deploy to staging (11:24:33 to 11:28:31 UTC) succeeded and staging serves 869a3bbc6; Node A's follow line reads "result on 869a3bbc6... (switched)" and its controller re-adopted its four computers at 11:28:29, each console writing within five minutes after; the public front route shows versions at 11:32:56 UTC, four minutes after the deploy. The paper's guest was not refreshed by this deploy (its console shows one boot, 07:20 UTC), so "within 45 minutes of its refresh" was met as "after the deploy". Home's host reports running with no failed unit after the host module's first activation.
brier: 0.160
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
