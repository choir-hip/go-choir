---
id: 20261225T1340Z-paper-seq-18788873-clears-on-boot-replay
recorded: 2026-12-25T13:40Z
who: performance orchestrator (Gemini 4 Neon)
kind: deployed-proof
p: 0.9
settle_by: 2026-12-25T18:00Z
evidence_source: boot replay log lines (runReplayPhase/Reconstruct reaching sequence >= 18788873 and elapsed replay duration) plus scripts/check-live-paper-health exit 0 (LIVE PAPER HEALTH: OK) and paper:health_unhealthy cleared after deploying this commit
status: open
---
After deploying this commit to staging, the live Paper VM
(`vm-1669020adcece51c2f5ff9b6df399ef5`) refreshes through boot
`runReplayPhase`/`Reconstruct` under the 30-minute `bootstrapBudget`, discards
the prepared row at seq `18788873`, replays seq `>= 18788873` from the
canonical tape, clears `paper:health_unhealthy`, and passes
`scripts/check-live-paper-health` with exit 0 (`LIVE PAPER HEALTH: OK`).

Settling this claim true proves boot-replay recovery only; it does **not**
prove `inPlaceRecoveryTimeout = finalizeTimeout` (5m), because `Reconstruct`
refuses `recoverPreparedInPlaceLocked` (`internal/computerevent/appender.go:1322`).
The 5m in-place recovery timeout protects running computers and requires an
actual in-place recovery observation or controlled `d@e` drill for live proof.
