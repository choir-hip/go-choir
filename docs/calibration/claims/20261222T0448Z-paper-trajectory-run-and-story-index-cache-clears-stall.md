---
id: 20261222T0448Z-paper-trajectory-run-and-story-index-cache-clears-stall
recorded: 2026-12-22T04:48Z
who: lead
kind: runtime
p: 0.85
settle_by: 2026-12-22T06:30Z
evidence_source: live scripts/check-live-paper-health against node-b and https://choir.news past minute 10 of the refreshed Paper VM after the trajectory-run lookup and story-index cache land
status: open
---
Landing the textureowner trajectory-index run lookup (no ListLifecycleRunsByChannel full choir.run scans in wake paths) and the generation-invalidated story-index cache/singleflight makes scripts/check-live-paper-health exit 0 (LIVE PAPER HEALTH: OK, HTTP 200 status=ready, 0 current-boot OOM kills, a fresh front story published, paper:publish_stale cleared) past minute 10 of the refreshed Paper VM.
