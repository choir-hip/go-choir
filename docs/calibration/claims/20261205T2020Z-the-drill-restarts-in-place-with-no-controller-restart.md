---
id: 20261205T2020Z-the-drill-restarts-in-place-with-no-controller-restart
recorded: 2026-12-05T20:20Z
who: lead
kind: landing
p: 0.6
settle_by: 2026-12-06T08:00Z
evidence_source: on staging after the landing and a re-pin of Node A (whose controller restart re-adopts the drill account's computer) - that computer's Firecracker process killed on Node A, then one POST of move/restart answering restarted with no restart of the site's controller in between, the placement epoch unchanged, and a 200 with the drill key through the public staging address
status: settled
settled: 2026-12-05T20:33Z
outcome: true
evidence: with a53430f2f on both hosts and Node A's controller restarted at 20:30:53 UTC by the re-pin (so the drill account's computer was a re-adopted guest), its Firecracker process was killed at 20:31:28. The first move/restart call, sent at 20:31:32, answered 200 "restarted" at 20:31:47 with the placement at epoch 11 as before, and the computer answered 200 with the drill key through the public staging address. The controller's start time was still 20:30:53 afterwards - it was not restarted.
brier: 0.16
---
With the stale-entry rule deployed on both hosts, the drill account's computer, re-adopted by Node A's controller and then killed, is brought back by the first move/restart call with no other operator step.
