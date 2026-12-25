---
id: 20261225T1925Z-wave-p4b-cuts-wm-derived-and-prominence-allocs
recorded: 2026-12-25T19:25Z
who: performance orchestrator (Gemini 4 Neon)
kind: performance
p: 0.75
settle_by: 2026-12-27T18:00Z
evidence_source: live Paper pprof alloc_space profile at ~39 active minutes after deploying Wave P4b, compared against the 2026-12-25T18:49:18Z boot+56m baseline on 3cd58e6ef (239.59 GB total)
status: settled
settled: 2026-12-25T22:12Z
outcome: true
evidence: live Paper boot+40m profile on 51a59d04ece6 (2026-12-25T22:11:52Z, boot up 41 min, 240 routing progress lines, 38 intake polls, 0 OOM, 0 alerts, RSS 2.04 GiB, procmem RSS 2.51 GiB, MemAvailable 5.02 GiB, live inuse_space 973.39 MB vs 1,197.56 MB at 3cd58e6ef boot40 and 3,494.25 MB at boot55) measured the 5 target sites at 4.42 GB combined (4,526.17 MB vs 48.48 GB at 3cd58e6ef boot55 [11.0x cut] and 30.83 GB at boot40 [7.0x cut]): latestValidatedScores 3,228.48 MB (was 16,417.89 MB), buildSourcesByEntityFor absent/0 (was 8,962.87 MB), evaluateSurpriseRouting absent/0 (was 8,114.73 MB), localRegion.func3 1,297.69 MB (was 9,690.03 MB), sourceGeometry absent/0 (was 6,454.49 MB). Side note: the same profile surfaced a new 40.22 GB alloc_space (17.44%) / 77.89 MB inuse_space regression in computeGroundForecasts (out.collisions rebuilt on every collision event inside getGround), addressed by Wave P4c.
brier: 0.0625
---
After deploying Wave P4b (`wm-wave-p4b-derived-cache-and-batch-prominence`) to
the live Paper and capturing a comparable ~39 active-minute `alloc_space`
profile, combined cumulative allocations of `latestValidatedScores`,
`buildSourcesByEntityFor`, `evaluateSurpriseRouting`, `localRegion.func3`, and
`sourceGeometry` fall from `48.46 GB` (measured on `3cd58e6ef` at
`2026-12-25T18:49:18Z`: `16.03 + 8.75 + 7.92 + 9.46 + 6.30 GB`) to at most
`16 GB` (`>= 3x` cut across those five sites).
