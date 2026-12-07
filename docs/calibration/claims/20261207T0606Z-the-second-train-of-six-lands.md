---
id: 20261207T0606Z-the-second-train-of-six-lands
recorded: 2026-12-07T06:06Z
who: lead
kind: landing
p: 0.5
settle_by: 2026-12-07T10:00Z
evidence_source: the lane run of lane/train-2; the lander's log; main's CI run and the staging deploy; staging's build commit; Node A's follow; a publication on the public front route dated after the deploy
status: open
---

Six reviewed changes in one lane (`train-2`, 18 commits) land in one
landing: publishing from a site (P1, P2), the relay's story, backup and
release routes (P3 to P5), the move's work check and busy handling (G1, F1,
F2), the service tap policy (S3b), the operator routes for services (S7a)
and the nix evaluation checks in a lane job. Main's CI is green, staging
serves the commit, Node A follows it and keeps its computers, and the paper
publishes after the deploy's refresh.

False if a commit is dropped, the lander sets the lane aside, CI or the
deploy is red, or no story is published within 45 minutes of the refresh.
Known: the six ran together once in a lane run and failed in three places
where they meet (a parity table row, two evaluation checks' tags, one
Standing line); those are fixed in one commit and the failing checks pass
locally. Not known: the rest of that run's Go shards under the fix, and the
two newly tagged evaluation checks on the CI runner.
