---
id: 20261229T1450Z-k23-b2-rematerialize-history-catalog-lifecycle
recorded: 2026-12-29T14:50Z
who: K23 B2 implementation
kind: experiment
p: 0.9
settle_by: 2026-12-30T14:50Z
evidence_source: local uncached Go test runs on pinned SHA 95b3792ae19ec1e94e3e99964f297eeb359ebd5e before and after the B2 lifecycle fix
status: settled
settled: 2026-12-29T15:24Z
outcome: true
evidence: Before fix, TestRematerializeFromTapeQuarantinesHistoryCatalogAndRebuildsWorker failed at 95b3792ae19ec1e94e3e99964f297eeb359ebd5e with worker ErrConflict (catalog head 7 is beyond projection head 5) and unquarantined history-catalog.db. After fix, go vet, -race lifecycle/quiescence tests across historyread/agentcore/autoputer, full uncached historyread (2.29s/11.70s -race), full uncached autoputer (86.61s), actorruntime (20.16s), apihandler (2.70s), and agentcore restore/rematerialize/checkpoint/history tests (37.65s) all passed.
brier: 0.01
---
Before the B2 fix at 95b3792ae19ec1e94e3e99964f297eeb359ebd5e, a new E2E regression test in internal/autoputer rematerializing a computer with a caught-up history catalog from H2 back to an earlier checkpoint H1 fails with historycatalog.ErrConflict and leaves history-catalog.db unquarantined; after the lifecycle fix across internal/historyread, internal/agentcore, and internal/autoputer, the reproduction plus rollback, quiescence, live-handle refusal, authority isolation, and stale/divergent catalog tests pass uncached alongside the touched package suites.
