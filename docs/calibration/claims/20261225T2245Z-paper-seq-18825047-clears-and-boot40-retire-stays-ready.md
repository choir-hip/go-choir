---
id: 20261225T2245Z-paper-seq-18825047-clears-and-boot40-retire-stays-ready
recorded: 2026-12-25T22:45Z
who: performance orchestrator (Gemini 4 Neon)
kind: deployed-proof
p: 0.9
settle_by: 2026-12-26T02:00Z
evidence_source: boot replay log lines clearing seq >= 18825047, scripts/check-live-paper-health exit 0 immediately, at minute-7, and after boot+40m StartTelemetryRetirement with zero projection_repair_required wedges and autoputer RSS < 4.5 GiB
status: settled
settled: 2026-12-26T03:17Z
outcome: true
evidence: 106b791c0b0a boot replay cleared seq=18825047 removing 60313 ref rows in 4m40.6s (total 4m53.5s) at 01:48:26Z, passed scripts/check-live-paper-health exit 0 immediately (02:00Z, RSS 2.00 GiB), minute-7 (02:07Z, RSS 2.52 GiB), and boot+42m retirement (02:26:51Z, 50 ops / 169 revs, slowest 3.513s, RSS 2.36 GiB, 0 OOM, 0 alerts); double-proved on 78e4cb7440e7 with 10 consecutive passes (501 ops / 1620 revs, slowest 376ms-7.4s, RSS 2.40 GiB)
brier: 0.01
---
After deploying this commit to staging, the live Paper VM
(`vm-1669020adcece51c2f5ff9b6df399ef5`) clears `seq=18825047` via boot replay
(with covering `idx_og_key_index_lookup` order, revision-filtered `og_bodies`,
and chunked 400-row deletes), clears `paper:health_unhealthy` and
`paper:inference_quiet`, passes `scripts/check-live-paper-health` with exit 0
(`LIVE PAPER HEALTH: OK`) immediately and at the minute-7 sweep, and remains
`ready` with 0 `projection_repair_required` wedges, 0 kernel OOM kills, and
`autoputer RSS < 4.5 GiB` through the boot+40m `StartTelemetryRetirement`
`texture source set retirement` window (skipping any `>50,000`-ref mega-doc
with `doc_too_large` rather than wedging).
