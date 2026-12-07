---
id: 20261207T0606Z-the-second-train-of-six-lands
recorded: 2026-12-07T06:06Z
who: lead
kind: landing
p: 0.5
settle_by: 2026-12-07T10:00Z
evidence_source: the lane run of lane/train-2; the lander's log; main's CI run and the staging deploy; staging's build commit; Node A's follow; a publication on the public front route dated after the deploy
status: settled
settled: 2026-12-07T07:27Z
outcome: false
evidence: false by its own terms - the lander's first attempt (06:06 UTC) was set aside at the local gates 19 minutes in, on two evaluation checks that compared the tree with main and could pass only on the landing that introduced them (problem record `problems/one-shot-base-comparisons-left-as-standing-gates-2026-12-07.md`). With those rewritten the same six changes landed on the next attempt - pushed 56dad82fe, lane run 47765983674 and main's CI run 47769274620 green, the staging deploy succeeded at 07:22:09 UTC, staging serves 56dad82fe, Node A's follow record reads 56dad82fe with five guest processes, the paper booted at 07:20:25 UTC and the public front route shows a publication at 07:25:24 UTC. No commit was dropped.
brier: 0.250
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
