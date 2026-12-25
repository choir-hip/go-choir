---
id: 20261225T1230Z-wave-p3-halves-worldmachine-allocs-and-rss
recorded: 2026-12-25T12:30Z
who: implementation sub-agent (Claude Sonnet 5.6)
kind: performance
p: 0.2
settle_by: 2026-12-27T00:00Z
evidence_source: a heap alloc_space profile of the live Paper at boot+17 minutes after the staging deploy of the landing commit, with the autoputer VmHWM read on the same boot, compared with the 2026-12-25T12:26:52Z profile on 90b9c5e94a79
status: settled
settled: 2026-12-25T18:34Z
outcome: false
evidence: live Paper boot+41m profile on 3cd58e6ef (2026-12-25T18:33:38Z, ~24 active min after 16.5m WAL replay) measured autoputer VmHWM 3.24 GiB (3,393,224 KiB > 2.0 GiB; RSS 2.96 GiB, inuse_space 1,197.56 MB vs 3,030.54 MB on 81875c352, HWM down 1.45 GiB from 4.69 GiB), total alloc_space 154.59 GB (vs 480.75 GB), Wave P3 target sites 41.38 GB (1.72 GB/min vs 4.48 GB/min on 81875c352; copyMaps 31.79 GB via concurrent-reader copyHeld, detectEmergentBeatsIndexed and effectiveEventGeometryIndexed absent from top allocs), 0 OOM, 0 alerts; conjunction failed on VmHWM <= 2.0 GiB while textureSourceSetRetireLoadRows remains active until Wave P4a lands
brier: 0.04
---
On the live Paper after the landing commit deploys, a comparable boot+17 minute
window shows both: cumulative alloc_space of `(*Snapshot).copyMaps`,
`detectEmergentBeatsIndexed`'s outlet storage, `EvaluateSurpriseRouting` and
`effectiveEventGeometryIndexed` together at most 27 GB (they were about 54 GB of
87.66 GB), and `autoputer` VmHWM at most 2.0 GiB (it was 3.94 GiB). The first
half is likely; the RSS half is doubtful, because much of the peak may lie
outside these sites.
