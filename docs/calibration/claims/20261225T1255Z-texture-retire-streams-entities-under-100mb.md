---
id: 20261225T1255Z-texture-retire-streams-entities-under-100mb
recorded: 2026-12-25T12:55Z
who: implementation sub-agent (DeepSeek v4.1 Flash via OpenCode)
kind: deployed-proof
p: 0.8
settle_by: 2026-12-26T12:00Z
evidence_source: a boot+40m live Paper heap profile with active entity-verification evidence in the same boot/window (retire pass logs or alloc_space showing textureSourceSetRetirePrepare / textureSourceSetRetireLoadEntities executed) and scripts/check-live-paper-health after deploying this change, showing textureSourceSetRetirePrepare + textureSourceSetRetireLoadEntities at most 100 MB live heap (was 1,053.46 MB at boot+40m on 90b9c5e94a79), 0 kernel OOM kills in the boot, and autoputer RSS below 3.0 GiB while the source-set retirement drain runs
status: settled
settled: 2026-12-25T17:15Z
outcome: false
evidence: boot+57m live Paper heap profile on 81875c352 (boot55-heap.pb.gz, 16:57Z, live goroutine inside textureSourceSetRetireLoadEntities at line 799) showed Prepare (3.00 MB) + LoadEntities (11.93 MB) = 14.94 MB live heap (<= 100 MB, 70.5x cut from 1,053.46 MB), 0 OOM kills, and LIVE PAPER HEALTH: OK, but the conjunctive autoputer RSS < 3.0 GiB clause failed (RSS 3.86 GiB, HWM 4.69 GiB) because textureSourceSetRetireLoadRows.func2 retained 2,172.62 MB (71.69% of live heap)
brier: 0.64
---
After deploying this change to live Paper
(`vm-1669020adcece51c2f5ff9b6df399ef5`), a boot+40m heap profile taken while
the retirement drain is active (evidenced by retire pass logs or `alloc_space`
showing `textureSourceSetRetirePrepare` and `textureSourceSetRetireLoadEntities`
actually ran in that boot/window) shows `textureSourceSetRetirePrepare` and
`textureSourceSetRetireLoadEntities` together at most 100 MB live heap
(1,053.46 MB at 2026-12-25T12:49:47Z on `90b9c5e94a79`), with
`scripts/check-live-paper-health` OK, 0 kernel OOM kills in the boot, and
`autoputer` RSS below 3.0 GiB while the source-set retirement drain runs.
