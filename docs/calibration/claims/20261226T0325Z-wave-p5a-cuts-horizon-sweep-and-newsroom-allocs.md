---
id: 20261226T0325Z-wave-p5a-cuts-horizon-sweep-and-newsroom-allocs
recorded: 2026-12-26T03:25Z
who: Claude Sonnet 5.6 implementation sub-agent (Wave P5a)
kind: performance
p: 0.7
settle_by: 2026-12-29T18:00Z
evidence_source: live Paper boot+40m pprof alloc_space profile after deploying Wave P5a, compared against the boot+46m profile of 78e4cb7440e7
status: open
---
After deploying Wave P5a to the live Paper and capturing a `boot+40m` heap
profile that includes at least one horizon sweep pass, cumulative `alloc_space`
of `runWMHorizonSweepPass` is at most `18.0 GB`, a cut of at least `5x` from
`89.92 GB` (`43.84%` of `205.10 GB` on `78e4cb7440e7` at `boot+46m`).
