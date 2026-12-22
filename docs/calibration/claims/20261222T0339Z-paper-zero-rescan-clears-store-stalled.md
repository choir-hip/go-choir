---
id: 20261222T0339Z-paper-zero-rescan-clears-store-stalled
recorded: 2026-12-22T03:39Z
who: lead
kind: runtime
p: 0.85
settle_by: 2026-12-22T05:00Z
evidence_source: live scripts/check-live-paper-health run against node-b and https://choir.news immediately after staging deploy and again past minute 10 of the refreshed paper VM
status: settled
settled: 2026-12-22T04:45Z
outcome: false
evidence: Live 230bc37c4 at minute 9 reported HTTP 503 status=store_stalled with 383,890 read-pool waits (1,437,980 ms) in 9 min: goroutine profiling showed g=304836 holding SQLStore.snapshotSem >60s inside ReadObjectSnapshotFiltered via textureowner.reactivatePassivatedTextureRun -> ListLifecycleRunsByChannel decoding every choir.run body, while 8 concurrent management_task slots ran PublishStoryIndex full-DB scans of texture_document and story_index on each turn
brier: 0.7225
---
Deploying train-p0-health-zero-rescan-w6a (PromoteEmergentBeatWithSnapshot, Store.GetEntity, dedup-before-materialize, default SQLite WAL readConns=12, and P0 paper health checks) makes scripts/check-live-paper-health exit 0 (LIVE PAPER HEALTH: OK) both after deploy and past minute 10 of the refreshed Paper VM (HTTP 200 status=ready without 503 store_stalled, 0 current-boot OOM kills, autoputer RSS under 3.0 GiB, newest story age <= 90 min).
