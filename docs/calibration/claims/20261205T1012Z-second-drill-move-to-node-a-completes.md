---
id: 20261205T1012Z-second-drill-move-to-node-a-completes
recorded: 2026-12-05T10:12Z
who: lead
kind: experiment
p: 0.3
settle_by: 2026-12-05T14:00Z
evidence_source: the move receipt on home for the drill account's computer (outcome, image hashes, epochs, steps), the placement row, home's stuck count
status: open
---

With the stopped-entry and site guests fixes deployed, Node A on the same guest release and its controller given home's boot timeouts, a fresh move of the drill account's computer from Node B to Node A reaches `moved` with equal image hashes, needing at most `resume` (no code change, no host change, no abandon). False if it stops for a reason that needs a landing or a host change, or if it has to be abandoned. The steps from the copy onward have never run on real hosts; the audit named the start on the site and the guest's first calls home as the likeliest stops.
