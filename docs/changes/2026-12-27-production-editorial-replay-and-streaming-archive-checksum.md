---
date: 2026-12-27
title: Production-backed editorial replay parity and streaming archive checksum
class: orange
---
What: `internal/editorial` now replays actual Autopaper projection batches
(`computerevent.ProjectionBatch` `object_recorded`/`object_edge_recorded` ops
carrying production `choir.publication`, `choir.publication_version`,
`choir.artifact_manifest`, `choir.wm_event`, `choir.wm_settlement` and
`choir.wm_citation` objects) into a SQLite projection keyed by canonical event
sequence, with deterministic state/cursor digests, epoch binding, enforced
cursor expectations, out-of-order recomputation, conflict refusal, atomic
rollback, full reconstruction (`FullWitness`), rebuild (`Rebuild`/
`RebuildWithEpoch`) and `MigrateRebuildDerived` for isolated migrations.
Witnesses build production `FrontStory`-shaped rows and call
`frontrank.RankScored` for the order and score, report production-compatible
routes, latest-revision identity, explicit-zero vs absent prominence,
depth/source/word inputs, lead eligibility and each publication either as an
included story or with an explicit selection/exclusion reason
(`state_*`/merge, private access policy, publish mode, owner allowlist,
tombstone, missing publication, no versions). World-machine prominence
forecasts bind to exact source-revision keys; settlement, supersession and
expiry are evaluated at the explicit witness clock; history references render
revision supersession, forecast supersession/settlement/expiry and merge or
withdrawal state. A production-schema PostgreSQL fixture in
`internal/platform/editorial_replay_integration_test.go` mutates the real
`PublishTexture`/`MergeDuplicatePublication` service, records the resulting
production objects as projection batches, and compares the incremental witness
at a fixed head/clock with `ListFrontStories` + `frontrank.RankScored`
(ordered routes, scores, selection/exclusion, revision identity), with full
reconstruction, with a fresh rebuild, and with the same witness read from an
isolated migrated copy before and after exact rollback. A production-schema
SQLite (`store.OpenFresh`) fixture with seeded `og_objects` and a projection
head covers isolated migration and exact rollback in `internal/editorial`.
`internal/platform/history_archive.go` now validates the fetched archived
receipt object's exact byte size and SHA-256 with a fixed-size streaming
SHA-256 (`streamReceiptObjectSHA256`/`verifyArchivedReceiptFile`) instead of
`os.ReadFile`, and the gzip JSONL scanner accepts a context
(`scanReceiptArchiveObjectContext`) checked per decode/visit; cancellation is
returned as the context error, size/digest mismatches as `ErrCorrupt`, and
missing/unreadable files as `ErrUnavailable`.
Why: The previous editorial slice was a synthetic closed model with a second
toy ranker and no production event/route/score/revision comparison, could not
refuse stale cursors or changed epochs, and did not prove parity across
production ranking, full rebuild and isolated migration. Archived receipt
checksum verification loaded a whole 50k-row archive object into memory and
ignored cancellation during checksum/scan.
Proof: Local only under `GOTOOLCHAIN=go1.26.10 GOFLAGS=-mod=mod`:
`go test ./internal/editorial -count=1` passes production projection replay,
out-of-order delayed older revision, explicit zero vs absent score, exact
forecast revision binding, settlement/supersession/expiry clock boundaries,
time advance without events, merge/private/withdrawal/owner-mode/tombstone/
owner-allowlist exclusions with full accounting, stale-cursor/epoch refusal,
injected mid-apply failure and reopen/resume, production-schema SQLite fixture
with isolated migration pre/post witness parity and exact rollback; targeted
`go test ./internal/platform -run
'TestEditorialReplayMatchesProductionFrontPathAndIsolatedMigration|TestHostHistoryLocator|TestArchivedReceiptLookupHonorsCanceledContext|TestStreamReceiptObjectSHA256|TestVerifyArchivedReceiptFile|TestScanReceiptArchiveObjectContext'`
passes the real PostgreSQL production-schema fixture comparison and streaming
cancellation/exact-byte/digest tests. Not deployed, not activated live, no
live Paper data read, no production latency or hardware proof claimed.
Replaced: The synthetic `revision.*`/`forecast.*`/`score.*` event schema and
hand-written witness ranker in `internal/editorial`; the `os.ReadFile` full
archived-object checksum in `internal/platform/history_archive.go` and the
context-free archive scanner call. No feature switch added.
Undo: Revert this commit; changes are local to the storage-redesign working
branch and additive. Protected surfaces: read-only archived receipt/tap
reads and editorial projection fixtures; no canonical writes, tape mutation,
route projection, acceptance, provider calls, checkpoint/restore, auth or
privacy changes. Limitations: editorial projection is still not wired into
production boot/beats/front and no live activation is performed; the
production PostgreSQL service is only a disposable test oracle; scores-file
overlay/section list from `scores.json` is not replayed by the witness (the
manifest `prominence` pointer, including explicit zero vs absent, is); the
isolated migration tests use sealed SQLite editorial/production-schema
fixtures, not the Paper store or a PostgreSQL copy; archived receipt recovery
still fetches one temp file and scans it after streaming the checksum (one
temp-file double read remains, not a full-object allocation).
