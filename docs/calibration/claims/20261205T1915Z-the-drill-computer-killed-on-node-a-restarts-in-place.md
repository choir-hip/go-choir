---
id: 20261205T1915Z-the-drill-computer-killed-on-node-a-restarts-in-place
recorded: 2026-12-05T19:15Z
who: lead
kind: landing
p: 0.55
settle_by: 2026-12-06T08:00Z
evidence_source: on staging after the landing and a re-pin of Node A - the drill account's computer's Firecracker process killed on Node A, the site's status then saying not running, one POST of move/restart answering restarted, and a 200 with the drill key through the public staging address, with the placement epoch unchanged
status: open
---
With the restart act deployed on both hosts, the drill account's computer, killed on Node A, is brought back by one move/restart call with no other operator step and answers through the public address at the same placement epoch.
