---
id: 20261205T1012Z-second-drill-move-to-node-a-completes
recorded: 2026-12-05T10:12Z
who: lead
kind: experiment
p: 0.3
settle_by: 2026-12-05T14:00Z
evidence_source: the move receipt on home for the drill account's computer (outcome, image hashes, epochs, steps), the placement row, home's stuck count
status: settled
settled: 2026-12-05T10:26Z
outcome: true
evidence: move 30eb79b04a5a, requested 10:10:15 UTC, reached moved at 10:24:28 with no resume and no other act. Receipt - epochs 2, 3, 3; source and target image hashes equal over 34,359,738,368 bytes; steps preflight 6.0 s, hold 0.7 s, checksum 181 s, route lag 10 s, copy 637 s, start 12.4 s (healthy), verify, bind, complete, supersede; paused 660 s. Placement placed on the site at epoch 3, no mark; home's stuck count none; no VM process for it on Node B and the image kept there as superseded; on the site the guest resumed with a tail of zero and appended through the relay (tape head 198318 to 198322, the last receipt at 10:24:22).
brier: 0.49
---

With the stopped-entry and site guests fixes deployed, Node A on the same guest release and its controller given home's boot timeouts, a fresh move of the drill account's computer from Node B to Node A reaches `moved` with equal image hashes, needing at most `resume` (no code change, no host change, no abandon). False if it stops for a reason that needs a landing or a host change, or if it has to be abandoned. The steps from the copy onward have never run on real hosts; the audit named the start on the site and the guest's first calls home as the likeliest stops.
