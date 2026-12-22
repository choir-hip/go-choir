---
id: 20261222T0339Z-paper-zero-rescan-clears-store-stalled
recorded: 2026-12-22T03:39Z
who: lead
kind: runtime
p: 0.85
settle_by: 2026-12-22T05:00Z
evidence_source: live scripts/check-live-paper-health run against node-b and https://choir.news immediately after staging deploy and again past minute 10 of the refreshed paper VM
status: open
---
Deploying train-p0-health-zero-rescan-w6a (PromoteEmergentBeatWithSnapshot, Store.GetEntity, dedup-before-materialize, default SQLite WAL readConns=12, and P0 paper health checks) makes scripts/check-live-paper-health exit 0 (LIVE PAPER HEALTH: OK) both after deploy and past minute 10 of the refreshed Paper VM (HTTP 200 status=ready without 503 store_stalled, 0 current-boot OOM kills, autoputer RSS under 3.0 GiB, newest story age <= 90 min).
