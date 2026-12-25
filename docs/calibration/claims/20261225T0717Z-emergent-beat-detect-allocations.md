---
id: 20261225T0717Z-emergent-beat-detect-allocations
recorded: 2026-12-25T07:17Z
who: implementation sub-agent (DeepSeek v4.1 Flash via OpenCode)
kind: performance
p: 0.75
settle_by: 2026-12-26T07:00Z
evidence_source: a 10-minute alloc_space profile of the live Paper after the staging deploy of the landing commit showing worldmachine.detectEmergentBeatsIndexed tenth-or-less and worldmachine.DetectEmergentBeats at most 5.5 GB relative to the previous live allocation, plus the lane CI run green on the landing commit
status: open
---
The landed change cuts `detectEmergentBeatsIndexed` allocations at least 10x
while returning identical `EmergentBeatProposal` output, and on the live Paper
after deploy `worldmachine.detectEmergentBeatsIndexed` alloc_space is at most
3.98 GB (was 39.81 GB at 2026-12-25T06:50Z on `066591769`) and
`worldmachine.DetectEmergentBeats` alloc_space is at most 5.5 GB in a comparable
11-minute window. Holds when the frozen-reference equivalence test and the
`BenchmarkDetectEmergentBeatsIndexed` benchmark pass on CI, and the post-deploy
Paper alloc_space profile meets both bounds.
