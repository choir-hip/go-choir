---
id: 20261230T0012Z-snapshot-body-locality
recorded: 2026-12-30T00:12Z
who: lead
kind: experiment
p: 0.7
settle_by: 2026-12-31T01:00Z
evidence_source: lane CI objectgraph and worldmachine suites
status: open
---
Ordering batch lookups by integer body key will preserve canonical output,
missing-body refusal and transaction isolation under scrambled header order.
This predicts functional parity only. Live latency and WAL relief are separate.
