---
id: 20261205T0756Z-first-drill-move-to-node-a-completes
recorded: 2026-12-05T07:56Z
who: lead
kind: experiment
p: 0.35
settle_by: 2026-12-05T12:00Z
evidence_source: the move receipt home's controller returns for the drill account's computer (outcome, image hashes, epochs), the placement row, and the stuck count on home
status: settled
settled: 2026-12-05T08:00Z
outcome: false
evidence: the move request of 07:54:31 UTC was accepted (202), passed preflight in 30 ms and stopped at the hold 494 ms later, receipt outcome stuck, "the VM cannot be proven down on this host", placement left placed on Node B at epoch 1 marked failed@hold, stuck count 1. Cause read from code and the controller log - the mover's own stop leaves the VM in the manager's table as stopped and the proof of down read that as running. Nothing was copied. Record - docs/problems/no-running-computer-could-be-held-for-a-move-2026-12-05.md (on lane/stopped-not-up until it lands).
brier: 0.1225
---

The first cold move of a real computer between hosts, the drill account's computer from Node B to Node A, reaches the outcome `moved` on its first request with no operator resume or abandon: the receipt's source and target image hashes are equal, the placement reads placed on the site at the moving epoch, and home's stuck count is zero. False if it stops stuck at any step, is refused at preflight, or needs any second act, even if the computer is unharmed.
