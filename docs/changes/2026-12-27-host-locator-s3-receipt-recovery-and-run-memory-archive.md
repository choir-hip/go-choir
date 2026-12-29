---
date: 2026-12-27
title: Archived append-receipt locator recovery, run-memory archive readers and damaged-catalog startup refusal
class: red
---
What: Closed host opaque-locator recovery when a canonical append receipt
(`computer_event_append_receipts`) was moved to S3 by the existing
append-receipt archive (`receipt_archive.go`). With no hot receipt row,
`platform.Service.LookupHistoryRecord` reads the sealed event to learn its
sequence, finds the one `computer_event_receipt_archives` span covering it,
fetches that single object with the attached existing cold fetcher
(`s3cold.Client` via `SetTapeColdFetcher`) into a temporary directory, checks
its SHA-256, size and row count, scans the row for the exact sequence/computer/
event digest/kind, expands its stored event-head receipt (compact or full),
verifies the signed EventHeadReceipt (including receipt id and sequence) and
both pin receipts, and returns the same encrypted verified record. Nothing is
rehydrated, deleted or written back to hot receipt tables; a missing object is
`ErrUnavailable`, a checksum/row/receipt/scope mismatch is `ErrCorrupt`, and a
cross-computer handle remains refused. The in-memory disposable locator bound
(128 per computer, 256 computer slots) evicts oldest entries and re-resolves
them from the archived receipt/tape; a cold restart reuses the persisted index
when present, rebuilds from the archive when the index is missing, and refuses
a corrupt index without silently rebuilding it. Extended the verified history
catalog and reader to run-memory entries: the catalog records per-entry
logical identity, ordering metadata, projection digest and opaque handle, plus
recorded `run_memory_retire_recorded` operations, with SQLite triggers
invalidating the durable verified cursor on out-of-band mutation and a schema
marker that makes pre-run-memory catalogs report `ErrIncomplete` rather than
an authoritative empty history. `historyread.RunHistoryReader` adds
`ReadRunMemoryEntries` and `ReadRunMemoryEntriesForAgent`, verifying the
decrypted projection batch, per-entry digest, metadata and retirement state.
`agentcore.Runtime` adds archive-backed `ListRunMemoryEntries`,
`ListRunMemoryEntriesForAgent`, `ListRunEvents` and a runtime cursor-store
wrapper; run-memory reads in run setup, recovery, injections, compaction
summaries, research/texture/management/desk paths, the `rlm_reduce` inbox
cursor, run-event API and Texture owner memory reads now use the verified
archive when covered and fall back to the complete hot store only on
`ErrIncomplete`. Autoputer now distinguishes a damaged/unopenable history
catalog at startup from absent coverage: it installs
`historyread.RefusingHistoryReader` so every archive-backed historical read
returns a visible refusal (never silently reverting to hot authority) while
boot, the route surface and canonical guest writes remain available.
Why: Host locators whose canonical append receipts had aged into the S3
receipt archive could not be rebuilt after index eviction or cold restart,
turning a verified archive read into a false not-found. Run-memory entries,
inbox cursors and compaction-summary event ledgers were the remaining
unbounded direct hot-store readers named in the reader audit. A damaged guest
catalog at startup previously logged that the hot store remained authoritative,
violating the incomplete-only fallback policy.
Proof: Local real integration/race tests under `GOTOOLCHAIN=go1.26.10
GOFLAGS=-mod=mod` passed: `go test -race ./internal/historycatalog
./internal/historyread ./internal/historyarchive -count=1`; `go test -race
./internal/platform -run 'TestHostHistoryLocator|TestEventsPage|TestCorpusdColdTierReadThroughAndHealthStats|TestBundleExportWithColdTieredSegment|TestAppendReceiptJSONReadersExpand'
-count=1`; `go test -race ./internal/autoputer -run
'TestRuntimeHistoryArchive|TestHistoryCatchUp|TestDamagedHistoryCatalogAtStartup'
-count=1`; `go test -race ./internal/agentcore -run
'TestRunMemoryCompactionSummaryUsesVerifiedArchiveWhenCovered|TestRunEventsRoute|TestModelProvenance|TestCost'
-count=1`; and `scripts/check-entries`, `scripts/check-doc-standing`,
`scripts/check-goal-files`. New tests use real production-schema SQLite guest
stores and the real host event runtime/Postgres fixture, real
`ArchiveAppendReceipts` / `Rehydrate` archive surface with isolated fake S3
(`s3cold.Client` against `httptest`), and cover archived-receipt locator
recovery with one object fetch per resolution, opaque cross-computer refusal,
exact signed receipt/id/sequence verification, missing and corrupt/tampered
archive objects, eviction at a small bounded cache, cold restart with and
without the persisted host index, corrupt host index refusal, run-memory and
cursor parity including batched ops and recorded retirements, compaction
summary parity through the archive, damaged-catalog startup refusal without
hot fallback while canonical writes succeed, and legacy-catalog run-memory
marker incompleteness. Not deployed, not activated live, no live Paper data
read and no production latency/backlog/restore claim.
Replaced: Replaces the hot-receipt-only locator recovery in
`resolveHistoryLocator`, the hot-only run-memory/cursor/compaction readers in
runtime paths, and the silent hot fallback on `openHistoryArchive` startup
failure. No feature switch was added; no production activation, deploy, push
or live data was touched.
Undo: Revert this commit; all changes are additive to the storage-redesign
working branch and not activated. Protected surfaces: tape/evidence read paths
and archived canonical append-receipt reads (read-only, no canonical writes or
tape mutation), guest history catalog schema/readers, and privacy (host keeps
opaque handles/locators only, never decrypts private payloads). No Texture
canonical writes, route projection, acceptance, provider calls, checkpoint/
restore or auth changes; no heresy delta; no generic deletion or retention
widening. Evidence class: local real integration/race tests with production
schema fixtures and isolated fake S3 object storage; not deployed or live.

Reader audit and explicit dependency holds (2026-12-27):

- Wired to the verified archive through runtime construction/injection:
  `GET /api/runs/{id}/events`; run-kind/trajectory/owner-event readers (model
  provenance, search summaries, learning telemetry, run acceptance, Texture
  workflow verification, WebSocket catch-up, cost anomaly, texture diagnosis,
  API costs); run-memory entries in `run_memory`, `rlm_reduce`, research brief,
  texture frame, management tasks/controller, desk shots, engineering
  assignment; agent run-memory cursor reductions; compaction-summary event
  ledger; internal run-events route; Texture cell-author receipt and recovery
  occurrence memory.
- Held on the hot store (explicit dependency holds, retained): passivated
  conversation carry (`LatestActorRunMemoryEntries`, `carryCandidates`) because
  carry selection reads live run records and the retirement holder-safety order
  and needs verified run-record archive coverage plus retirement-path parity;
  `store/lifecycle.go`'s `SourceRunID` memory precondition inside the lifecycle
  transaction because the store has no injected runtime archive reader and
  requires atomic run-memory tail validation; the hot inbox-cursor cache
  (`MaxInboxCursorForAgent`) as fallback for direct store callers and
  runtimes with no archive reader, with transaction/write-path expectations;
  retirement selection (`run_memory_retire.go`) as live write authority whose
  decisions are recorded as retire ops for archive reads; texture owner and
  API cost handlers when constructed without their Core/owner-event reader
  (test/legacy wiring only; production wires Core/owner listener). The legacy
  `ListRunMemoryEntriesOG` has no production caller.

Limits: no live activation/deploy or live Paper measurement; the host index
file is persisted only when first created, so later lazily resolved locators
still re-resolve after a cold restart (now including archived receipts); each
independent locator resolution fetches its one archive object (no archive
object cache is added); catalog `Open` still validates the verified step prefix
once and uses one SQLite connection; run-memory catalog rows store metadata and
digests, not bodies; old catalogs without the run-memory marker need a verified
rebuild for run-memory archive reads; carry/lifecycle/cache holds remain on the
hot store until their own parity work lands.

Follow-up 2026-12-27 (`history-reader-carry-and-consumer-retirement-gate`):
passivated carry and the runtime max-cursor path now use verified archive
readers with incomplete-only fallback (the run-record stream has its own
legacy-catalog `ErrIncomplete` marker); both remain live holds while that
fallback or a direct-store/retirement-selection path reads hot rows.
`store/lifecycle.go` source-run memory, run-memory retirement selection, the
hot cursor cache for direct store callers and handler fallbacks remain explicit
hot holds, now named in the source-audit-bound consumer inventory. No retention
rule or retire op changed.
