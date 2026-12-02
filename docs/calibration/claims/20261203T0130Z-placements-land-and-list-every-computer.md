---
id: 20261203T0130Z-placements-land-and-list-every-computer
recorded: 2026-12-03T01:30Z
who: lead
kind: landing
p: 0.55
settle_by: 2026-12-03T12:00Z
evidence_source: scripts/land-queue --wait-staging mh-p1-placements (exit code, attempts); main's CI run and deploy job; on Node B the internal placements route of vmctl and the count of ownerships; a wake of the drill computer after the deploy
status: open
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
