---
id: 20261222T0721Z-p0-sqlite-health-read-pool-and-pk-redrive-clears-store-stalled
recorded: 2026-12-22T07:21Z
who: lead
kind: runtime
p: 0.78
settle_by: 2026-12-22T08:45Z
evidence_source: scripts/check-live-paper-health and live Paper VM console log on Node B past minute 15 after p0-sqlite-health-read-pool-and-pk-redrive deploys
status: open
---
After deploying `p0-sqlite-health-read-pool-and-pk-redrive` (moving `/health`'s three SQLite probes and read-only store queries off `s.db` onto `s.readDB`, adding partial index `idx_texture_mutations_pending`, and rewriting `SQLiteLog.RedriveFamilyStatus` as two primary-key seeks) to staging/Node B and soaking past minute 15 of the Paper VM's new boot:
1. `scripts/check-live-paper-health` exits `0` (`LIVE PAPER HEALTH: OK`, `0` open paper alerts, `HTTP 200 status=ready`, `0` OOM kills, newest story `< 90 min`).
2. The current-boot Paper VM console log records `0` `store_stalled` events attributed to `RedriveFamilyStatus` or `CountPendingAgentMutations`, and `0` `sqlite3SchemaClear` connection-teardown stacks.
