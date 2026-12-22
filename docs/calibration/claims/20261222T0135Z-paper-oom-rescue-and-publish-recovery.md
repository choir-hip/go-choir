---
id: 20261222T0135Z-paper-oom-rescue-and-publish-recovery
recorded: 2026-12-22T01:35Z
who: lead
kind: runtime
p: 0.90
settle_by: 2026-12-22T04:00Z
evidence_source: live procmem and go tool pprof heap profile on vm-1669020adcece51c2f5ff9b6df399ef5 past minute 7 (after startWMHorizonSweep) and minute 12 (after RetireTelemetry), plus fresh story publication timestamp on https://choir.news/api/platform/publications/front
status: settled
settled: 2026-12-22T03:39Z
outcome: false
evidence: f11221a59 eliminated the OOM loop (0 current-boot OOM kills, autoputer RSS 2.07 GiB at min 7 and 1.71 GiB at min 12, Go inuse_space 571.89 MB) and resumed publishing, but check-live-paper-health at 03:14Z-03:36Z reported P0 BROKEN HTTP 503 status=store_stalled (pprof showed 1.21 GB in worldmachine.mapKeysSorted during PromoteEmergentBeat rescans saturating read_pool max_open=4)
brier: 0.81
---
Deploying the Paper VM rescue train (streaming worldmachine.detectEmergentBeatsIndexed, read-pool/singleflighted SnapshotCache + serialized ReadObjectSnapshotFiltered, indexed RetireTelemetry jump without skip cap, actor WAL read pool, and restored live capture intake task minting) eliminates the 7.7 GiB minute-5 OOM-kill loop (autoputer RSS stays under 2.5 GiB past minute 7 and minute 12 with zero new kernel OOM kills), keeps /health answering HTTP 200 without 60s store_stalled lockups, and resumes live story publishing on choir.news within 30 minutes of VM refresh.
