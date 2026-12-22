---
id: 20261222T0756Z-paper-disk-relief-7d-carry-reclaims-run-memory
recorded: 2026-12-22T07:56Z
who: lead
kind: runtime
p: 0.80
settle_by: 2026-12-22T20:00Z
evidence_source: live Paper VM retirement/vacuum console logs and persistent_disk used_percent via scripts/check-live-paper-health within 12 hours after paper-disk-relief-7d-carry-and-actor-prune deploys
status: open
---
After deploying `paper-disk-relief-7d-carry-and-actor-prune` (lowering `runMemoryCarryMaxAge` from 30d to 7d and running bounded 500-row batch blanking of `actor_updates.content` >7d old on the retirement wake):
1. Live Paper VM run-memory retirement retires a material share of the 7-30 day carry backlog (1.24M rows at 2026-12-22 07:02Z) and subsequent `incremental_vacuum` drops persistent disk usage below 87.0% (from 87.7% baseline).
2. `scripts/check-live-paper-health` remains `LIVE PAPER HEALTH: OK` (`EXIT=0`, zero new `store_stalled` regressions from actor content blanking).
