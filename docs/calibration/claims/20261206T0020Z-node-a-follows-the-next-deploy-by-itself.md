---
id: 20261206T0020Z-node-a-follows-the-next-deploy-by-itself
recorded: 2026-12-06T00:20Z
who: lead
kind: landing
p: 0.65
settle_by: 2026-12-06T12:00Z
evidence_source: the first CI run on main after this landing whose deploy job deploys to home - its step "Node A follows the deploy" ends green and prints "follow-home: switched to <that commit>" or "already that build", and afterwards Node A's site-follows-commit file holds that commit and a request with the drill key through the public staging address answers 200, with no command run on Node A by hand
status: settled
settled: 2026-12-06T04:05Z
outcome: true
evidence: CI run 47604043511 for d4effca48: the step "Node A follows the deploy" of the deploy job ended success, its log ending "follow-home: result on d4effca484e98bb851df3048cec2aaed865e2703 (switched)" at 03:45:50 UTC; Node A's record file names that commit, its controller restarted at 03:45:49 with five computers still running, and the drill account's computer answered 200 through the public staging address two minutes later
brier: 0.123
---
With the follow step in the deploy job, the next deploy to home is followed by Node A without anyone running a command on it.
