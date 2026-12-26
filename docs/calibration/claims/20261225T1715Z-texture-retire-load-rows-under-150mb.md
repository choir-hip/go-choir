---
id: 20261225T1715Z-texture-retire-load-rows-under-150mb
recorded: 2026-12-25T17:15Z
who: performance orchestrator (Gemini 4 Neon)
kind: deployed-proof
p: 0.75
settle_by: 2026-12-26T18:00Z
evidence_source: a live Paper heap profile taken while the source-set retirement drain is active (alloc_space showing textureSourceSetRetireLoadRows, textureSourceSetRetirePrepare, and textureSourceSetRetireLoadEntities ran in that boot) plus scripts/check-live-paper-health showing textureSourceSetRetireLoadRows <= 150 MB live heap (was 2,172.62 MB on 81875c352 boot+57m), Prepare + LoadEntities <= 100 MB, 0 kernel OOM kills, LIVE PAPER HEALTH: OK, and autoputer RSS < 3.0 GiB while the retirement drain runs
status: open
---
After deploying `texture-retire-stream-rows` (compact zero-pointer
`textureRetireRefRow` + byte arena + connected-component `(DocID, RevisionID)`
streaming) to live Paper (`vm-1669020adcece51c2f5ff9b6df399ef5`), a heap
profile captured while the source-set retirement drain is active (`alloc_space`
showing `textureSourceSetRetireLoadRows`, `textureSourceSetRetirePrepare`, and
`textureSourceSetRetireLoadEntities` ran) shows
`textureSourceSetRetireLoadRows` at most `150 MB` live heap (down from
`2,172.62 MB` / `12.26M` objects on `81875c352` at boot+57m),
`textureSourceSetRetirePrepare` + `textureSourceSetRetireLoadEntities` at most
`100 MB`, `0` kernel OOM kills, `scripts/check-live-paper-health` exit `0`
(`LIVE PAPER HEALTH: OK`), and `autoputer` RSS below `3.0 GiB` while the
retirement drain runs.
