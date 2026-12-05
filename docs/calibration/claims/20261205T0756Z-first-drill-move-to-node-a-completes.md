---
id: 20261205T0756Z-first-drill-move-to-node-a-completes
recorded: 2026-12-05T07:56Z
who: lead
kind: experiment
p: 0.35
settle_by: 2026-12-05T12:00Z
evidence_source: the move receipt home's controller returns for the drill account's computer (outcome, image hashes, epochs), the placement row, and the stuck count on home
status: open
---

The first cold move of a real computer between hosts, the drill account's computer from Node B to Node A, reaches the outcome `moved` on its first request with no operator resume or abandon: the receipt's source and target image hashes are equal, the placement reads placed on the site at the moving epoch, and home's stuck count is zero. False if it stops stuck at any step, is refused at preflight, or needs any second act, even if the computer is unharmed.
