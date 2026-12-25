---
id: 20261225T2215Z-wave-p4c-cuts-ground-collision-allocs
recorded: 2026-12-25T22:15Z
who: performance orchestrator (Gemini 4 Neon)
kind: performance
p: 0.85
settle_by: 2026-12-27T18:00Z
evidence_source: live Paper boot+40m pprof alloc_space and inuse_space profile after deploying Wave P4c, compared against the 2026-12-25T22:11:52Z boot+40m baseline on 51a59d04ece6
status: open
---
After deploying Wave P4c (`wm-wave-p4c-ground-collisions`) to the live Paper
and capturing a comparable `boot+40m` heap profile, combined cumulative
`alloc_space` of `computeGroundForecasts`, `(*collisionLayer).getBase`, and
`(*snapshotDerived).refreshForCollisions` drops from `40.22 GB`
(`40,222.68 MB`, `17.44%` of `230.66 GB` on `51a59d04ece6` at
`2026-12-25T22:11:52Z`) to at most `2.0 GB` (`>= 20x` cut), and their combined
live `inuse_space` drops from `77.89 MB` to at most `25 MB`.