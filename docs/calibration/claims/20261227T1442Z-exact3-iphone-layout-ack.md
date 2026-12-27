---
id: 20261227T1442Z-exact3-iphone-layout-ack
recorded: 2026-12-27T14:42Z
who: lead
kind: experiment
p: 0.7
settle_by: 2026-12-30T14:00Z
evidence_source: Port Live 16 physical iPhone captures with Swift post counts
status: settled
settled: 2026-12-27T14:54Z
outcome: true
evidence: Port Live 16 ack-check.py passed seven physical launches, 14 full allocations with label ink and 14 posts.
brier: 0.09
---

A provider that waits for the first requested height to reach layout
before measuring the next attached view will leave both charts 336 points
high with visible titles and totals, with exactly two posts per launch.
Test four joint arrivals, both stagger orders and before attachment.
A collapse, missing labels or extra posts refute this. Missing device
receipts leave it open. This checks one window and unconstrained heights.
