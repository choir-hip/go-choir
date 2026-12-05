---
id: 20261205T1915Z-the-drill-computer-killed-on-node-a-restarts-in-place
recorded: 2026-12-05T19:15Z
who: lead
kind: landing
p: 0.55
settle_by: 2026-12-06T08:00Z
evidence_source: on staging after the landing and a re-pin of Node A - the drill account's computer's Firecracker process killed on Node A, the site's status then saying not running, one POST of move/restart answering restarted, and a 200 with the drill key through the public staging address, with the placement epoch unchanged
status: settled
settled: 2026-12-05T19:36Z
outcome: false
evidence: with 7c6415f10 on both hosts the drill account's computer's process was killed on Node A at 19:30:20 UTC. Two move/restart calls (19:30:54 and about a minute later) answered 200 "already running" - the site's controller had re-adopted that guest after its own restart and never learns that a re-adopted process exited, so it reported it running. After a restart of the site's controller at 19:32:51 (an operator step the claim excluded) the call at 19:32:54 answered "restarted" at 19:33:35, the placement stayed at epoch 11, and the computer answered 200 through the public staging address. The act works; the claim of no other step does not hold.
brier: 0.303
---
With the restart act deployed on both hosts, the drill account's computer, killed on Node A, is brought back by one move/restart call with no other operator step and answers through the public address at the same placement epoch.
