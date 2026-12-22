---
id: 20261222T0448Z-paper-trajectory-run-and-story-index-cache-clears-stall
recorded: 2026-12-22T04:48Z
who: lead
kind: runtime
p: 0.85
settle_by: 2026-12-22T06:30Z
evidence_source: live scripts/check-live-paper-health against node-b and https://choir.news past minute 10 of the refreshed Paper VM after the trajectory-run lookup and story-index cache land
status: settled
settled: 2026-12-22T06:08Z
outcome: false
brier: 0.7225
evidence: "Deployed b427430de on Node B (Main CI 50978750578). Slice 1a eliminated 96x of SQLite read-pool waits (1,437,980 ms on 230bc37c4 -> 15,002 ms total, 0 new waits from 05:35Z to 05:54Z), dropped RSS to 2.66 GiB with 0 OOM kills, and published a fresh 5-source story at 05:49:14Z (clearing paper:publish_stale). However, scripts/check-live-paper-health still exited 1 at minute 13 (stale front), minute 24 (stale front), and minute 32 (paper /health timeout + paper:health_unhealthy) because 12 consecutive 15s SnapshotCache load timeouts (load worldmachine scope: context deadline exceeded) drove write_pool waits to 415s. Settled false because Slice 1a alone did not make scripts/check-live-paper-health exit 0 past minute 10."
---
Landing the textureowner trajectory-index run lookup (no ListLifecycleRunsByChannel full choir.run scans in wake paths) and the generation-invalidated story-index cache/singleflight makes scripts/check-live-paper-health exit 0 (LIVE PAPER HEALTH: OK, HTTP 200 status=ready, 0 current-boot OOM kills, a fresh front story published, paper:publish_stale cleared) past minute 10 of the refreshed Paper VM.
