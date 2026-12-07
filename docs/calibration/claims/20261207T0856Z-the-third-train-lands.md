---
id: 20261207T0856Z-the-third-train-lands
recorded: 2026-12-07T08:56Z
who: lead
kind: landing
p: 0.55
settle_by: 2026-12-07T13:00Z
evidence_source: the lane run of lane/train-3; the lander's log; main's CI run and the staging deploy; staging's build commit; Node A's follow line; a publication on the public front route dated after the deploy
status: settled
settled: 2026-12-07T10:35Z
outcome: false
evidence: false by its own terms - the lander's first attempt (09:12 UTC) set the lane aside at the suites step, 54 minutes in, nothing pushed - both of its CI runs (47787679941, 47793019535) failed on tests the train does not touch, an intermittent placement test in internal/proxy that came in with the second train (its fixture closed the front server before the guests whose hooks refresh through it; reproduced locally under the race detector, fixed in the train as c56b8eb78) and a phone shared-code store test that timed out at 5 s on a slow runner. The train is unchanged apart from that test fix and is being landed again.
brier: 0.303
---

The third train (the host module and the home fact, the service VM proof
script, the follow's journal reader as a deployed script, and one commit
where they meet standing checks) lands on main on the lander's first
attempt after a green lane run, the deploy succeeds, Node A follows to the
same commit with its computers running, and the paper publishes a story
within 45 minutes of its refresh.

False if a commit is dropped, the lander sets the lane aside, CI or the
deploy is red, Node A does not reach the commit, or no story is published
in that time. Known: the lane's first run failed in two real places (a
seam test that refused a read, a gates line the cover check refuses), both
fixed and passing locally, and one capsule seccomp test failed with
"permission denied" loading a filter, which this train does not touch and
which I take for the runner. Not known: whether that failure repeats, and
how the host module's change to the home host's own file behaves in a real
switch on Node B (it has been evaluated, never activated).
