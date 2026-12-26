---
id: 20261225T2215Z-wave-p4c-cuts-ground-collision-allocs
recorded: 2026-12-25T22:15Z
who: performance orchestrator (Gemini 4 Neon)
kind: performance
p: 0.85
settle_by: 2026-12-27T18:00Z
evidence_source: live Paper boot+40m pprof alloc_space and inuse_space profile after deploying Wave P4c, compared against the 2026-12-25T22:11:52Z boot+40m baseline on 51a59d04ece6
status: settled
settled: 2026-12-26T03:17Z
outcome: true
evidence: live Paper 78e4cb7440e7 boot+46m pprof (2026-12-26T03:15:15Z, 205098.42 MB total alloc / 1018.94 MB live inuse) measured computeGroundForecasts 250.87 MB + collisionLayer.getBase.func1 15.14 MB + refreshForCollisions 0.51 MB = 266.51 MB alloc (150.9x cut from 40222.68 MB) and 3.10 MB live inuse (25.1x cut from 77.89 MB), well below 2.0 GB and 25 MB thresholds
brier: 0.0225
---
After deploying Wave P4c (`wm-wave-p4c-ground-collisions`) to the live Paper
and capturing a comparable `boot+40m` heap profile, combined cumulative
`alloc_space` of `computeGroundForecasts`, `(*collisionLayer).getBase`, and
`(*snapshotDerived).refreshForCollisions` drops from `40.22 GB`
(`40,222.68 MB`, `17.44%` of `230.66 GB` on `51a59d04ece6` at
`2026-12-25T22:11:52Z`) to at most `2.0 GB` (`>= 20x` cut), and their combined
live `inuse_space` drops from `77.89 MB` to at most `25 MB`.