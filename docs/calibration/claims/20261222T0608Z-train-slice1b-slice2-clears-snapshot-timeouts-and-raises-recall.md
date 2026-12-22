---
id: 20261222T0608Z-train-slice1b-slice2-clears-snapshot-timeouts-and-raises-recall
recorded: 2026-12-22T06:08Z
who: lead
kind: runtime
p: 0.70
settle_by: 2026-12-22T07:30Z
evidence_source: live Paper VM console log and scripts/check-live-paper-health on Node B past minute 10 after train-slice1b-slice2 (a8a9dd8f1) deploys
status: open
---
Deploying train-slice1b-slice2 (a8a9dd8f1: detached 90s write-through SnapshotCache + idle surprise-routing skip + event_layer strict Law L9, unmapped peer lead recall, shadow-router logging, and 1-batch wm_bundle egress commits) eliminates repeated 15s `load worldmachine scope: context deadline exceeded` errors past minute 10 on the live Paper VM, keeps `/health` at `HTTP 200 status=ready` with 0 OOM kills, and emits live `event layer shadow route:` logs with corroborated multi-outlet events.
