---
id: 20261222T0608Z-train-slice1b-slice2-clears-snapshot-timeouts-and-raises-recall
recorded: 2026-12-22T06:08Z
who: lead
kind: runtime
p: 0.70
settle_by: 2026-12-22T07:30Z
evidence_source: live Paper VM console log and scripts/check-live-paper-health on Node B past minute 10 after train-slice1b-slice2 (a8a9dd8f1) deploys
status: settled
settled: 2026-12-22T06:35Z
outcome: true
brier: 0.0900
evidence: "Verified live on Node B past minute 13 of a8a9dd8f1 (boot 06:20:42Z): 0 load worldmachine scope: context deadline exceeded across console.log.1 and console.log (down from 12+ timeouts/3m on b427430de); read_pool waits 0 (0 ms); HTTP 200 status=ready, 0 OOM kills, RSS 2.14 GiB (MemAvailable 5.07 GiB), fresh 12-source story published at 06:30:55Z (3.3 min old); live event layer shadow route logs emitted (27 would_park, 3 would_attach_quiet, 2 would_feed including 4-outlet corroborated ev-a613928c44484e45d811 new_origins=3 total_origins=4)."
---
Deploying train-slice1b-slice2 (a8a9dd8f1: detached 90s write-through SnapshotCache + idle surprise-routing skip + event_layer strict Law L9, unmapped peer lead recall, shadow-router logging, and 1-batch wm_bundle egress commits) eliminates repeated 15s `load worldmachine scope: context deadline exceeded` errors past minute 10 on the live Paper VM, keeps `/health` at `HTTP 200 status=ready` with 0 OOM kills, and emits live `event layer shadow route:` logs with corroborated multi-outlet events.
