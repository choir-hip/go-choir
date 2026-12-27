---
date: 2026-12-27
title: Historyread permanent source failures, visible known-corruption refusal and replay-authority unreadable batches
class: orange
---
What: During a runtime session, a permanent catch-up failure before any catalog
step now overrides incomplete coverage for the same computer until a successful
drain. Verified reads remain available. Conversation carry and inbox cursor
fallback require incomplete coverage alone. The refusal is held in memory and
must be rediscovered after process restart.
`historyread.ProjectionRecorder` and `BackfillProjectionHistory` now
wrap malformed source record, non-canonical event/receipt, digest, scope,
projection stream identity, catalog-entry validation and malformed replay-page
JSON/type failures in permanent `historycatalog.ErrCorrupt` (target/head
conflicts `ErrConflict`) so the catch-up worker never retries them as
transient; ordinary transport/index errors stay transient. Producer host
lookup errors are classified through the shared host-error mapper (corruption
and forbidden permanent, not-found/unavailable transient), empty host records
are refused, and entry fields are validated before catalog write.
`VerifyProjectionRecord` now mirrors `computerevent.resolveProjectionBatch`'s
actual replay authority: only an authenticated private sealed projection
batch whose plaintext fails JSON syntax is the zero-op unreadable stand-in;
public broken payloads and payloads that parse but fail validation stay
corrupt. Both live/recovery records and backfill records with `Batch: nil`
pass through this one check: a genuine unreadable step is recorded with
`Unreadable: true`, zero ops and zero entries so catalog coverage still
refuses the range and readers visibly refuse; public broken, invalid
validation and claimed-unreadable-but-valid records fail closed as
`ErrCorrupt` without recording a step. `RunHistoryReader` normalises catalog
`ErrIncomplete` to visible `ErrCorrupt` only when the catalog's verified
prefix contains a known unreadable projection step (using `LastTapeStep` and a
full-prefix `TapeCoverageStatus`, no catalog changes), keeping ordinary
behind-head and legacy run-memory marker incompleteness as `ErrIncomplete`.
Runtime run-history/run-memory/cursor/route fallback now requires
`ErrIncomplete` alone, never an error that also names corruption, conflict,
forbidden or unavailable, so known corruption refuses in recovery paths too.
Why: Red review finding 4: malformed historyread producer/backfill failures
were retried forever with backoff; a catalog known to hold an unreadable
projection step was reported only as `ErrIncomplete` and silently served from
the hot store; and the producer's unreadable path trusted
`record.Batch.Unreadable` while backfill always passed `Batch: nil`, so real
legacy unreadable sealed batches and falsely claimed unreadable records were
handled inconsistently with replay authority.
Proof: Local disposable production-schema fixtures with
`GOTOOLCHAIN=go1.26.10 GOMAXPROCS=2 GOFLAGS=-mod=mod`, bounded `-p 2`:
`go test -p 2 ./internal/historyread -count=1`,
`go test -p 2 ./internal/agentcore -run
'TestRuntimeHistoryReadersRefuseKnownCorruptionWithoutHotFallback|TestRunEventsRouteUsesArchiveReaderWithFallbackAndVisibleRefusal|TestRunMemoryCompactionSummaryUsesVerifiedArchiveWhenCovered'
-count=1`, and `go test -p 2 ./internal/autoputer -run
'TestRuntimeHistoryArchive|TestHistoryCatchUp|TestDamagedHistoryCatalog'
-count=1` all passed. New regression tests cover every malformed producer
source record/canonicalization/digest/scope/stream/entry case, backfill
malformed records/gap/lineage/receipt/empty-page/malformed-page/head cases,
permanent catch-up wait-for-wake and recovery, backfill with `Batch: nil` on a
genuine private sealed JSON-syntax unreadable batch (zero ops/entries,
coverage `ErrIncomplete`, every reader method visible `ErrCorrupt`), public
broken/private validation failures refused with no step, claimed unreadable
valid/public records refused, and ordinary behind-head/legacy-marker
incompleteness still `ErrIncomplete`. Not deployed, not activated live, no
live/private data read, no push/PR/deploy and no native build.
Replaced: Plain transient errors from historyread producer/backfill,
digest-only acceptance of claimed unreadable batches, `Batch.Unreadable`-only
unreadable classification, blanket `ErrIncomplete` reader fallback and
`ErrIncomplete` runtime fallback that ignored co-wrapped stronger refusals.
Undo: Revert this commit; changes are additive to the unpublished storage
redesign branch and not deployed. Protected surfaces: guest history catalog
writes through the verified producer and archive-backed historical read paths
(run events, run kind, trajectory, owner events, run memory, cursor and
run-events route); no canonical tape writes, `historycatalog` change, restore,
retirement/carry work, auth/session, model/provider call, deploy routing or
private data access. Evidence class: local disposable production-schema
fixtures and existing autoputer e2e history/restore tests, not deployed or
live. Heresy delta: none. Residuals: unreadable batches are still historical
data loss and now visibly refuse all archive reads through the prefix,
including run-memory recovery paths, until rebuild/repair; host replay page
transport errors without a typed JSON decode cause remain transient; local
proof only, no independent review.
