---
id: 20261205T2105Z-the-watcher-restarts-the-drill-computer-with-no-operator-call
recorded: 2026-12-05T21:05Z
who: lead
kind: landing
p: 0.7
settle_by: 2026-12-06T08:00Z
evidence_source: on staging after the landing - the drill account's computer's Firecracker process killed on Node A, no operator call made, and within four minutes a 200 with the drill key through the public staging address, the placement epoch unchanged, and home's journal showing the site watch restarted it
status: settled
settled: 2026-12-05T21:33Z
outcome: true
evidence: with 90894ba82 on both hosts, the drill account's computer's Firecracker process was killed on Node A at 21:30:19 UTC (503 through staging straight after) and no call was made. Home's journal - "site watch ... is down on node-a at placement epoch 11 - restarting it in place" at 21:31:29 and "restarted" at 21:31:45. A 200 with the drill key through the public staging address 90 seconds after the kill; the placement still node-a, placed, epoch 11.
brier: 0.09
---
With the site watcher deployed at home, the drill account's computer, killed on Node A, answers again within four minutes with no operator call.
