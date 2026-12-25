---
id: 20261225T1925Z-wave-p4b-cuts-wm-derived-and-prominence-allocs
recorded: 2026-12-25T19:25Z
who: performance orchestrator (Gemini 4 Neon)
kind: performance
p: 0.75
settle_by: 2026-12-27T18:00Z
evidence_source: live Paper pprof alloc_space profile at ~39 active minutes after deploying Wave P4b, compared against the 2026-12-25T18:49:18Z boot+56m baseline on 3cd58e6ef (239.59 GB total)
status: open
---
After deploying Wave P4b (`wm-wave-p4b-derived-cache-and-batch-prominence`) to
the live Paper and capturing a comparable ~39 active-minute `alloc_space`
profile, combined cumulative allocations of `latestValidatedScores`,
`buildSourcesByEntityFor`, `evaluateSurpriseRouting`, `localRegion.func3`, and
`sourceGeometry` fall from `48.46 GB` (measured on `3cd58e6ef` at
`2026-12-25T18:49:18Z`: `16.03 + 8.75 + 7.92 + 9.46 + 6.30 GB`) to at most
`16 GB` (`>= 3x` cut across those five sites).
