# Historyread malformed source records retry as transient and known corruption falls back to the hot store (2026-12-27)

Status: fixed in the unpublished storage redesign branch; recorded before the
fix. No live Paper data, production store, deploy, push, PR or destructive
operation was touched.

## Problem

Red review finding 4 on the unpublished storage redesign branch names four
linked defects in `internal/historyread` and its runtime wiring:

1. **Malformed source records become transient retries.** `ProjectionRecorder`
   and `BackfillProjectionHistory` return plain errors for malformed records,
   non-canonical bytes, digest mismatches, scope mismatches, malformed receipts
   and invalid projection stream identities. `CatchUpWorker` only treats
   `historycatalog.ErrCorrupt`, `ErrConflict` and `ErrForbidden` as permanent,
   so these errors are retried forever with backoff instead of refusing.
2. **Known corruption is hidden as incomplete coverage.** The guest catalog
   records an unreadable projection step and refuses coverage through it with
   `ErrIncomplete`. Runtime readers and the run-events API fall back to the
   hot store on `ErrIncomplete`, so a catalog that knows its verified prefix
   contains an unreadable batch is silently served from hot authority rather
   than visibly refusing. The same fallback applies to run-memory reads used
   in recovery paths.
3. **Unreadable sealed batches do not match replay authority.**
   `computerevent.resolveProjectionBatch` treats only a private, authenticated
   sealed projection batch whose plaintext fails JSON syntax as the no-change
   unreadable stand-in. A public broken payload or a batch that parses and
   fails validation still fails closed. The producer relied on
   `record.Batch.Unreadable` alone and verified only digests, and backfill
   always passes `Batch: nil`, so a retried/backfilled catalog either fails a
   real legacy unreadable batch as permanent corruption or could accept a
   claimed unreadable record that replay authority would refuse.
4. **Coverage must not be fabricated.** Recording an unreadable step must mark
   it unreadable with zero ops and no entries so coverage continues to refuse
   the range; a payload that does not match replay authority's unreadable rule
   must record no step at all.

## Evidence

- `internal/historyread/producer.go`: record computer/sequence/digest checks,
  event decode/digest/scope/canonical bytes checks, event-head receipt decode,
  host lookup error pass-through, and `appendForIdentity` stream validation
  return plain errors; `unreadable` is taken only from `record.Batch != nil &&
  record.Batch.Unreadable` and skips envelope/decrypt verification.
- `internal/historyread/backfill.go`: empty page and sequence gap return
  `ErrIncomplete`; canonical event/receipt failures return plain errors;
  `Batch` is always nil; errors from the producer are wrapped and inherit the
  same classification.
- `internal/historyread/reader.go`: all catalog `ErrIncomplete` results are
  passed through to `agentcore.Runtime` and `handlerRunEvents`, which fall back
  to the hot store only for `ErrIncomplete`; a known unreadable step is not
  distinguished from ordinary lag.
- `internal/historycatalog/catalog.go`: `TapeCoverageStatus` refuses an
  unreadable step in range as `ErrIncomplete`; the design comment says the
  marker is so coverage refuses to claim absence through it.
- `internal/computerevent/appender.go` `resolveProjectionBatch` and
  `internal/computerevent/projection_batch.go` `ErrProjectionBatchUnreadable`
  define the actual replay authority rule.

## Failure list, written before implementation

- Producer malformed source record, non-canonical event/receipt, digest
  mismatch, scope mismatch, stream identity and entry validation failures are
  permanent (`errors.Is` a permanent sentinel, `catchUpPermanent` true) and
  write no catalog step.
- Backfill malformed replay page records (scope, sequence gap, lineage,
  canonicalization, digest, receipt canonicalization, malformed page JSON,
  empty page before target) are permanent and write no catalog step.
- Catch-up worker does not timer-retry a permanent error; it waits for a new
  wake or shutdown and can recover on a later wake.
- Backfill with `Batch: nil` on a genuine private JSON-syntax unreadable sealed
  batch mirrors replay authority: verifies receipts/digests and records one
  unreadable step with zero ops and zero entries; `TapeCoverageStatus` still
  refuses the range as incomplete; readers return a visible `ErrCorrupt`
  refusal (not `ErrIncomplete`) and runtime/API paths do not fall back to the
  hot store.
- Backfill with `Batch: nil` on a public broken payload or a private payload
  that parses but fails batch validation fails closed as permanent corrupt and
  records no step; a producer record that claims `Batch.Unreadable` when the
  host record is not unreadable under replay authority is refused and writes
  no step.
- Ordinary incomplete coverage (catalog behind requested head, legacy catalog
  run-memory marker absent, legacy coverage fixtures) still returns
  `ErrIncomplete` so incomplete-only hot fallback remains intact.
- After a visible archive corruption refusal, restoring the corrupted host
  index/tape allows the route to recover; no refusal state is latched.

## Belief

Wrapping every malformed source/scope/stream/canonicalization/digest error in
the producer and backfill with `historycatalog.ErrCorrupt` (and target/head
conflicts with `ErrConflict`) makes the catch-up worker permanent-classify
them. Classifying unreadable sealed batches through the same private/sealed/
JSON-syntax rule as `computerevent.resolveProjectionBatch` and recording the
unreadable marker for backfill as well as live/recovery apply keeps coverage
closed without fabricating entries. Normalising catalog `ErrIncomplete` to
`ErrCorrupt` only when the catalog's verified prefix actually contains an
unreadable step makes known corruption visible while preserving ordinary
incomplete-only hot fallback.

## Resolution

All failure-list items were reproduced first as tests in
`internal/historyread/corruption_test.go` and
`internal/agentcore/run_history_corruption_test.go`, then fixed in
`internal/historyread/{producer,backfill,verify,reader}.go` and
`internal/agentcore/{run_history,api_run_events}.go` without changing
`internal/historycatalog`, restore, retirement or carry work. Producer and
backfill malformed record/canonicalization/digest/scope/stream failures now
wrap `ErrCorrupt` (target/head conflict `ErrConflict`) and write no step;
backfill page decode errors that wrap JSON syntax/type failures are permanent
while ordinary transport errors stay transient; the catch-up worker's
permanent branch waits for a wake or shutdown and can recover on a later wake.
`VerifyProjectionRecord` mirrors `computerevent.resolveProjectionBatch`: only
a private sealed authenticated batch whose plaintext fails JSON syntax becomes
the zero-op unreadable stand-in, and both live/recovery and `Batch: nil`
backfill records pass through that check. A genuine unreadable step is
recorded as unreadable with zero ops and no entries so catalog coverage still
refuses it; public broken payloads, validation failures and claimed unreadable
records that replay authority would refuse fail closed as `ErrCorrupt` with
no step. Readers normalise catalog `ErrIncomplete` to visible `ErrCorrupt`
only when the catalog's verified prefix contains an unreadable step, while
ordinary behind-head coverage and legacy run-memory marker incompleteness keep
`ErrIncomplete`. Runtime archive fallback now falls back only when the error is
`ErrIncomplete` alone, never when it also names corruption/conflict/forbidden/
unavailable. The host index/tape corruption restore tests still recover after
the corruption is repaired. See
[the change entry](../changes/2026-12-27-historyread-corruption-refusal.md).

## Remaining error

Local disposable production-schema fixtures only; no deployment, activation,
push, PR, private data or independent two-seat review. Unreadable batches are
still historical data loss whose ops cannot be recovered; the catalog only
records that the step is unreadable so readers refuse instead of claiming
absence. Full-prefix unreadable detection reads the catalog's durable cursor
and two indexed step lookups; it does not scan entries. A catalog with any
known unreadable step in its verified prefix now refuses all archive reads
visibly, including run-memory reads used in recovery paths, until the catalog
is rebuilt or the archive is repaired; ordinary lag still falls back to the
hot store. Host replay page errors whose transport wraps neither JSON syntax
nor type failures (for example an oversized page response from the HTTP client)
remain transient because historyread cannot distinguish them from network
failures without a typed transport error.

A malformed source can stop catch-up before even one step is written.
A behind-head reader then sees no unreadable step and can silently use hot
fallback despite the worker having classified the source as corrupt.
Test the reader during that refusal, then after a successful drain.
