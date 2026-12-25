---
id: 20261225T1108Z-texture-retire-streams-without-3gib-spike
recorded: 2026-12-25T11:08Z
who: lead
kind: deployed-proof
p: 0.85
settle_by: 2026-12-26T12:00Z
evidence_source: scripts/check-live-paper-health and Paper console logs showing StartTelemetryRetirement/RetireTextureSourceSetsBacklog running on a refreshed boot containing this fix (boot+20 to boot+60 min)
status: settled
settled: 2026-12-25T12:49Z
outcome: false
evidence: live Paper 90b9c5e94a79 boot+40m (2026-12-25T12:49:47Z) procmem and boot40-heap.pb.gz (2,271.95 MB live inuse_space): 0 kernel OOM kills and LIVE PAPER HEALTH: OK, and 0 MB retained obj.Body/types.Revision, but hwm_kib spiked 3.94 -> 5.17 GiB (rss 3.81 GiB) above 3.0 GiB because textureSourceSetRetirePrepare prep.expectedEntities held 956.07 MB (42.08%) and textureSourceSetRetireLoadEntities held 97.39 MB (4.29%), 1,053.46 MB (46.4%) combined across pending revisions
brier: 0.7225
---
After deploying `paper-train-3` and this streaming fix to live Paper (`vm-1669020adcece51c2f5ff9b6df399ef5`), `scripts/check-live-paper-health` stays `OK` with 0 kernel OOM kills in the boot and `autoputer` RSS stays below 3.0 GiB through boot+20 to boot+60 min while `RetireTextureSourceSetsBacklog` runs (at least one `store: texture source set retirement:` drain or pass line logged).
