---
id: 20261222T0721Z-p0-sqlite-health-read-pool-and-pk-redrive-clears-store-stalled
recorded: 2026-12-22T07:21Z
who: lead
kind: runtime
p: 0.78
settle_by: 2026-12-22T08:45Z
evidence_source: scripts/check-live-paper-health and live Paper VM console log on Node B past minute 15 after p0-sqlite-health-read-pool-and-pk-redrive deploys
status: settled
settled: 2026-12-22T08:11Z
outcome: false
evidence: live Paper VM on bd1c196da. store_stalled was cured (0 store_stalled answers, 0 hits in 8 minutes), but GET /health timed out (context deadline exceeded after 3 s, 0 bytes) three times from 07:56:42Z to 07:58:33Z, tripped the R5 readiness guard and rolled the VM back to 8bc99ebd7491 (2026-12-07). A goroutine dump showed HandleHealth blocked on runningMu; see docs/problems/paper-health-blocked-on-running-mu-during-tape-commit-2026-12-22.md
brier: 0.6084
---
After deploying `p0-sqlite-health-read-pool-and-pk-redrive` (moving `/health`'s three SQLite probes and read-only store queries off `s.db` onto `s.readDB`, adding partial index `idx_texture_mutations_pending`, and rewriting `SQLiteLog.RedriveFamilyStatus` as two primary-key seeks) to staging/Node B and soaking past minute 15 of the Paper VM's new boot:
1. `scripts/check-live-paper-health` exits `0` (`LIVE PAPER HEALTH: OK`, `0` open paper alerts, `HTTP 200 status=ready`, `0` OOM kills, newest story `< 90 min`).
2. The current-boot Paper VM console log records `0` `store_stalled` events attributed to `RedriveFamilyStatus` or `CountPendingAgentMutations`, and `0` `sqlite3SchemaClear` connection-teardown stacks.
