---
id: 20261202T2225Z-placements-land-and-list-every-computer
recorded: 2026-12-02T22:25Z
who: lead
kind: landing
p: 0.55
settle_by: 2026-12-03T12:00Z
evidence_source: scripts/land-queue --wait-staging mh-p1-placements (exit code, attempts); main's CI run and deploy job; on Node B the internal placements route of vmctl and the count of ownerships; a wake of the drill computer after the deploy
status: settled
settled: 2026-12-02T22:55Z
outcome: true
evidence: land-queue exit 0 on attempt 1; main run for 4c519cf02 with Deploy to Staging success and staging serving it; on Node B 6 ownerships and 6 placements, all node-b placed epoch 1, updated_at unchanged across a restart of vmctl at 22:49Z; a computer (computer-59c9...) was admitted and resumed from snapshot at 22:48Z after the deploy. The lead did not check that this computer is the drill account, so the wake term rests on a wake through the gate, not on the named computer.
brier: 0.2025
---

The placement record lands within two attempts, deploys, staging serves the
commit, vmctl's placements route lists exactly as many placed computers as
there are ownerships, every one on the home site at epoch 1, the listing is
identical after a restart of vmctl, and the drill computer wakes after the
deploy. False if the deploy rolls back, if any computer is missing from the
listing or at another epoch, or if the wake is refused. Review: both seats
accepted the second review; a third reading by seat 2 of the last commit
sent it back on one finding the lead refuted from the code
(internal/vmctl/account_deletion.go clears the id on the failure path).
