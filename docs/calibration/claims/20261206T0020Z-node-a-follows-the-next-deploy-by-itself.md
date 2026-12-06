---
id: 20261206T0020Z-node-a-follows-the-next-deploy-by-itself
recorded: 2026-12-06T00:20Z
who: lead
kind: landing
p: 0.65
settle_by: 2026-12-06T12:00Z
evidence_source: the first CI run on main after this landing whose deploy job deploys to home - its step "Node A follows the deploy" ends green and prints "follow-home: switched to <that commit>" or "already that build", and afterwards Node A's site-follows-commit file holds that commit and a request with the drill key through the public staging address answers 200, with no command run on Node A by hand
status: open
---
With the follow step in the deploy job, the next deploy to home is followed by Node A without anyone running a command on it.
