---
id: 20261225T1108Z-texture-retire-streams-without-3gib-spike
recorded: 2026-12-25T11:08Z
who: lead
kind: deployed-proof
p: 0.85
settle_by: 2026-12-26T12:00Z
evidence_source: scripts/check-live-paper-health and Paper console logs showing StartTelemetryRetirement/RetireTextureSourceSetsBacklog running on a refreshed boot containing this fix (boot+20 to boot+60 min)
status: open
---
After deploying `paper-train-3` and this streaming fix to live Paper (`vm-1669020adcece51c2f5ff9b6df399ef5`), `scripts/check-live-paper-health` stays `OK` with 0 kernel OOM kills in the boot and `autoputer` RSS stays below 3.0 GiB through boot+20 to boot+60 min while `RetireTextureSourceSetsBacklog` runs (at least one `store: texture source set retirement:` drain or pass line logged).
