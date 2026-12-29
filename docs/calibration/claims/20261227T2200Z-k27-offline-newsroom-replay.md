---
id: 20261227T2200Z-k27-offline-newsroom-replay
recorded: 2026-12-27T22:00Z
who: implementation sub-agent
kind: experiment
p: 0.75
settle_by: 2027-01-10T00:00Z
evidence_source: Local go test of internal/newsroom and the deterministic sports/geography receipt from cmd/choir-newsroom-replay (no provider calls)
status: open
---
The offline persistent-newsroom replay will reproduce, from one sealed
Sports/Geography scenario, (a) the same receipt digest and edition witness
digests on a fresh full replay and after resume from an archive, (b) one
coalesced research run attributed to both desks plus a recorded reuse, (c) a
same-route revision with citation removal/addition lineage and a distinct
sibling publication, and (d) batched material wakes with zero wakes on
duplicate, clock-tick and unchanged-nomination batches. A test failure, a
non-identical replay digest, a duplicate revision/research effect, or a
missing unknown-cost marker makes the claim false; no live quality or token
saving is claimed by this experiment.
