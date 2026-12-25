---
id: 20261225T0252Z-flushed-captures-have-their-vectors
recorded: 2026-12-25T02:52Z
who: claude
kind: runtime
p: 0.65
settle_by: 2026-12-26T18:00Z
evidence_source: the "op=vector_neighbours shape=captures" lines of corpusd's journal on Node B after the deploy of the commit that adds this file
status: open
---
Captures reach the event flush with their vectors. Baseline, 2026-12-25 02:40Z to
02:47Z: 348 of 534 asked ids had none (65%). Test: over the first three hours
that begin ten minutes after corpusd restarts on that commit, the sum of
`unembedded` over the sum of `ids` is at most 0.25, with at least 300 ids. Fewer
ids lapse the claim.
