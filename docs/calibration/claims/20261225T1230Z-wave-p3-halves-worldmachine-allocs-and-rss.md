---
id: 20261225T1230Z-wave-p3-halves-worldmachine-allocs-and-rss
recorded: 2026-12-25T12:30Z
who: implementation sub-agent (Claude Sonnet 5.6)
kind: performance
p: 0.2
settle_by: 2026-12-27T00:00Z
evidence_source: a heap alloc_space profile of the live Paper at boot+17 minutes after the staging deploy of the landing commit, with the autoputer VmHWM read on the same boot, compared with the 2026-12-25T12:26:52Z profile on 90b9c5e94a79
status: open
---
On the live Paper after the landing commit deploys, a comparable boot+17 minute
window shows both: cumulative alloc_space of `(*Snapshot).copyMaps`,
`detectEmergentBeatsIndexed`'s outlet storage, `EvaluateSurpriseRouting` and
`effectiveEventGeometryIndexed` together at most 27 GB (they were about 54 GB of
87.66 GB), and `autoputer` VmHWM at most 2.0 GiB (it was 3.94 GiB). The first
half is likely; the RSS half is doubtful, because much of the peak may lie
outside these sites.
