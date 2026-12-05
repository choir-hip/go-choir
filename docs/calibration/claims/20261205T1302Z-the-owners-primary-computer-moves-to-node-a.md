---
id: 20261205T1302Z-the-owners-primary-computer-moves-to-node-a
recorded: 2026-12-05T13:02Z
who: lead
kind: experiment
p: 0.8
settle_by: 2026-12-05T18:00Z
evidence_source: the move receipt on home (outcome, hashes, epochs), the placement row, and a request with the owner's key through the public staging address answered by the computer on the site
status: settled
settled: 2026-12-05T13:20Z
outcome: false
evidence: move 0660a922f36d stopped at failed@start at 13:11:53 UTC (the start on the site timed out at 120 s; the guest's credential exchange was refused five times and its runtime gave up). It was abandoned (the first abandon stuck at abandoning@stop until the site's controller was restarted); the placement reads placed on Node B at epoch 3 and the computer answered the owner's key through the public staging address at 13:18:46. The fix needs a landing. Record - docs/problems/the-owners-computer-could-not-start-on-the-site-2026-12-05.md.
brier: 0.64
---

The owner's primary account's computer (always on, active) moves from Node B to Node A and answers through the public staging address from there, needing at most `resume`. False if it needs a landing, a host change or an abandon, or if the hold refuses it and it stays on Node B today. Five moves in a row have completed clean since the fixes, two of them of computers woken just before; this is the first of a computer in real use, so the hold may find it busy.
