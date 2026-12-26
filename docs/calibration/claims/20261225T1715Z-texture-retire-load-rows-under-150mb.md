---
id: 20261225T1715Z-texture-retire-load-rows-under-150mb
recorded: 2026-12-25T17:15Z
who: performance orchestrator (Gemini 4 Neon)
kind: deployed-proof
p: 0.75
settle_by: 2026-12-26T18:00Z
evidence_source: a live Paper heap profile taken while the source-set retirement drain is active (alloc_space showing textureSourceSetRetireLoadRows, textureSourceSetRetirePrepare, and textureSourceSetRetireLoadEntities ran in that boot) plus scripts/check-live-paper-health showing textureSourceSetRetireLoadRows <= 150 MB live heap (was 2,172.62 MB on 81875c352 boot+57m), Prepare + LoadEntities <= 100 MB, 0 kernel OOM kills, LIVE PAPER HEALTH: OK, and autoputer RSS < 3.0 GiB while the retirement drain runs
status: settled
settled: 2026-12-26T05:05Z
outcome: true
evidence: live Paper 9c0afd2a4634 boot+68m mid-drain capture (2026-12-26T05:05:24Z, boot68-9c0afd2a4-pass3-heap.pb.gz) with active goroutine 307605 inside retireTextureSourceSetsPass (texture_source_set_retire.go:2467) while removing ref rows: alloc_space confirmed LoadRows (1,558.00 MB), Prepare (8,169.30 MB), and LoadEntities (641.63 MB) ran heavily after draining 41,314+ ref rows across 113+ ops / 428+ revisions; inuse_space was 0.00 MB for LoadRows (<= 150 MB, down from 2,172.62 MB / 12.26M objects on 81875c352) and 0.00 MB for Prepare + LoadEntities (<= 100 MB); live autoputer RSS during active drain was 2.38 GiB (procmem 2,496,264 KiB) / 2.39 GiB (check-live-paper-health, < 3.0 GiB; boot peak hwm_kib stayed flat at 3.11 GiB, down 1.58 GiB from 4.69 GiB); 0 kernel OOM kills; scripts/check-live-paper-health exited 0 (LIVE PAPER HEALTH: OK, MemAvailable 4.81 GiB, disk 80.8%, newest story 2.3 min, 0 open alerts)
brier: 0.0625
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
