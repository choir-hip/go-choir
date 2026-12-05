---
id: 20261205T2240Z-the-drill-computer-is-refreshed-in-place-on-node-a
recorded: 2026-12-05T22:40Z
who: lead
kind: landing
p: 0.6
settle_by: 2026-12-06T10:00Z
evidence_source: on staging after the landing and a re-pin of Node A - one POST of move/refresh for the drill account's computer answering refreshed (or the watcher's log saying refreshed), the site's status naming the new release as the one it runs, the placement epoch unchanged, and a 200 with the drill key through the public staging address
status: settled
settled: 2026-12-05T22:45Z
outcome: false
evidence: with e2495c2af on both hosts, one POST of move/refresh for the drill account's computer at 22:27:46 UTC answered 200 "refreshed" with the placement at epoch 11 as before, and the computer answered 200 through staging. But the site's status then named the release it runs as cs4sjvf9..., not home's zdlh004s...; that computer is in the layered ring and boots the layered release, whose id differs. Home's watcher read that as still behind and refreshed it a second time at 22:28:12 (home's journal). So the release was delivered by the first call, the status did not name home's release, and a second restart happened that should not have. The watcher also refreshed four other computers on Node A in the same minute, as built.
brier: 0.36
---
With the refresh in place deployed on both hosts, the drill account's computer on Node A is given the current release by one refresh (the operator's call or the watcher's), without a move and without any other operator step.
