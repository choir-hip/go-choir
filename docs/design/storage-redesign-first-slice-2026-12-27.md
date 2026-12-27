# Storage redesign first slice: offline sealed measurement and lifecycle baseline

Standing: undecided | kind: wanted | settled-by: nothing; the slice 0/1 tools are built in this change, not proved on the Paper, and no migration is adopted | note: source plan supplied by the owner thread 2026-12-27; this file records the converged slice and what remains

Status: the original yellow slice (offline diagnostic, nonruntime baseline/gate,
documentation) plus the later working-branch integration sections below
(orange/red code, local disposable fixtures only). The original slice changed
no runtime API, behavior, tape format, evidence, package authority or retention
rule; later sections add history readers and retirement-planning controls on
the working branch without production activation, deployment or live data. It
does not run against the live Paper and does not claim the migration is solved.

The diagnosed starting state is
[`store-measurement-and-lifecycle-declarations-are-not-offline-or-gated-2026-12-27.md`](../problems/store-measurement-and-lifecycle-declarations-are-not-offline-or-gated-2026-12-27.md).
The converged rules from the storage redesign plan are:

- measure before migration;
- one custodian and one home per data kind;
- no generic horizon deletion and no private canonical writes to the host;
- logical history identity is distinct from physical offsets;
- archive byte parity comes before retention.

## 1. Offline read-only sealed-copy diagnostic

Code: `internal/storeoffline`, the complete offline helper
`storetables.ReadComplete` in `internal/storetables/offline.go`, and the command
`cmd/choir-store-measure`.

The input is one regular SQLite file that is an isolated, sealed copy. It is
opened read-only and immutable in one read-only transaction. An existing
`-wal`, `-shm` or `-journal` sidecar, a symlink, a directory, a changed file
stamp during the reading, a missing or ambiguous projection head, a size/header
disagreement, cancellation or any incomplete tree is refused with an error and
no report. Unlike the live `storetables` scanner there is no shared budget and
no 15 s per-tree cap; the caller's timeout is the only deadline.

The JSON report is hash-bound and schema-named: `schema:
choir.store-offline-measurement`, `schema_version: 2`, `snapshot.content_sha256`
(the SHA-256 of the exact sealed file, checkable with `--expected-sha256`), and
`report_sha256` over the canonical report body. `DecodeAndValidateReport`
refuses unknown fields, an unknown schema, a changed digest, a non-exact
reconciliation, incomplete logical coverage, or an inconsistent denominator.

The report records:

- **Snapshot identity and head:** caller `--snapshot-id`, the single
  `computer_event_projection_heads` row (computer, sequence, canonical, desired
  and effective heads, reducer version, credential revocation epoch), the file
  content SHA-256 and device/inode/size/mtime stamp, and optional expected
  head/sequence/computer/content checks.
- **Reading bounds:** start/finish/elapsed, context deadline,
  `per_tree_cap_millis: 0`, one read-only immutable transaction, complete,
  input unchanged, sidecars absent.
- **Exact physical reconciliation:** `table_btree_pages`, `index_btree_pages`,
  `table_overflow_pages`, `index_overflow_pages`, `freelist_pages` and
  `other_pages` sum exactly to `page_count`, and the same categories in bytes
  sum exactly to `file_bytes`. Within attributed pages it reports dbstat
  payload, unused and cell-overhead bytes. Per-tree rows and per-table rollups
  are included. `other` is what dbstat does not report (for example pointer-map
  and lock-byte pages).
- **Distinct logical payload estimates:** per table payload; object kinds
  joined to `og_bodies` and event kinds split by `event_kind` in
  `choir_events`; run memory by kind and by age bucket. These count stored
  column bytes only and are explicitly not physical kind sizes. Logical
  coverage is refused, not silently partial: the required current tables
  (`computer_event_projection_heads`, `og_objects`, `og_bodies`,
  `choir_events`, `choir_event_bodies`, `run_memory_entries`), their required
  columns and both header/body pairs must be present. An explicit
  `logical.denominator` names `non_shadow_table_stored_column_bytes`, lists
  shadow tables (for example FTS5 shadow tables) separately, excludes them
  from the share denominator, and reconciles non-shadow + shadow = all table
  payload bytes. Production-schema tests build a store with the real
  `internal/store`/`objectgraph` DDL and read it sealed.
- **No content or secrets:** only schema identifiers, validated kind labels,
  counts, sizes and dates-by-age bucket; no body, metadata text, title, key or
  path is copied into the report. One reading never claims growth or a trend.

Usage for a future measurement (local isolated copy only; never the live VM
store):

```
go run ./cmd/choir-store-measure \
  --db /path/to/isolated-restore/state.db \
  --snapshot-id <snapshot-record-id-or-root> \
  --expected-computer <computer-id> \
  --expected-head-sequence <head-sequence> \
  --expected-head <canonical-event-head> \
  --expected-sha256 <sha256-of-sealed-file> \
  --out /path/to/reading.json
```

### K23 adoption path

K23 station SD's next action is to measure the store by table on an isolated
restore of a sealed snapshot (the mission's own acceptance step 0). Adoption is:

1. Restore or materialize the newest sealed Paper snapshot into an isolated
   directory outside the Paper VM (the existing sealed snapshot + tail restore
   path; do not run the diagnostic on the live `/mnt/persistent/state.db`, and
   do not copy a torn live file).
2. Read the snapshot record's `store_head_sequence` and `store_head` (or the
   restored copy's `computer_event_projection_heads` row), ensure no sidecars
   remain, and run `cmd/choir-store-measure` with those expected values and a
   recorded snapshot id.
3. File the resulting JSON as the K23 step 0 reading and settle claim
   `20261227T1520Z-paper-offline-sealed-measurement-attribution`.
4. If the reading refuses (sidecar, incomplete, mismatch, changed input), file
   the refusal and repair the copy procedure rather than accepting a partial
   report. Rank later steps from the report's exact table/index/overflow/freelist
   shares and logical kind payloads; repeat at a second head before making any
   growth claim.

This slice does not run that measurement, does not copy the live store and does
not change K23's goal file. K27 station S0 ([persistent newsroom](../definitions/choir-persistent-newsroom-2026-12-27.md))
consumes the same isolated sealed measurement and reader inventory; K27 owns
editorial outcomes and the fixed-head/fixed-clock ranking comparison, while K23
owns physical storage changes. Neither migration nor a production ranking
change is implied by this slice.

## 2. Nonruntime lifecycle baseline and gate

Code: `internal/storagelifecycle`, with the generated baseline at
[`docs/evidence/storage-lifecycle-baseline-2026-12-27.json`](../evidence/storage-lifecycle-baseline-2026-12-27.json).

The baseline is derived, not hand-authored:

- object kinds, custodians, schema, identity and flags from
  `objectgraph.DefaultRegistry()` (whose custody comes from the existing desk
  and kernel-service manifests);
- package object kinds and custodians from the first-party app desk manifests
  (`appdesk.ImageRequired()` and `appdesk.FirstPartyDesks()`);
- event kinds and their retention classes from
  `internal/types/event_retention.go` via `types.EventKinds()`/`RetentionOf`;
- query keys from `objectgraph.DerivedKeyFamilies()`.

No new authority table is created. Existing kinds are `baseline_unclassified`
and default to retention `retain` (event kinds keep their existing
`event_retention.go` class). The legacy objectgraph registration label (`store:
"dolt"`) is kept separately as `legacy_store_label`; `physical_store` names
the current physical home (`guest_sqlite`, `host_postgres_graph`, or `unknown`
when the owner is reserved/unknown). The two are never conflated. Each kind's
inventory carries `privacy`, `hot_lookback`, `historical_readers` and
`dependencies`; existing baseline kinds default to `unknown` (retained), and a
declaration with an unknown inventory field must declare retention `retain`.
[`storage-lifecycle-inventory-2026-12-27.json`](../evidence/storage-lifecycle-inventory-2026-12-27.json)
records the K27 S0 categories (trajectory, prediction, evidence link, incident,
revision, edition and supporting evidence) with unknowns retained. `storagelifecycle.Evaluate`
refuses a new kind or a kind whose derived facts changed (custodian, schema,
query keys, identity, flags, legacy label, physical store, event retention)
without a declaration in `declarations.go`, and refuses a declaration that is
missing a field, uses a placeholder, uses an out-of-vocabulary value, or
disagrees with the derived custodian, schema, derived query keys or event
retention. Required declaration fields are `scope_home`, `custodian`,
`restore`, `retention`, `content_placement`, `schema`, an explicit `query_keys`
list (empty is explicit), `privacy`, `hot_lookback`, `historical_readers` and
`dependencies`. Tests cover missing/bad fields, unknown inventory without
retain, conflicting authority, unknown/duplicate declarations and unchanged
no-op evaluation, and a valid addition with explicitly empty query keys and
empty dependency list. The December 27 inventory is frozen by digest. Keep it
unchanged and declare additions and changes in declarations.go. The gate
compares current facts to that inventory.

This package is nonruntime: nothing calls it at run time and no runtime API or
behavior changes. It is a gate for new/changed kinds, not a migration.

## 3. Reader inventory and the first concrete reader

The reader problem is the keystone from the redesigned model: the hot store is
the only path to old history. Inventory from current code (non-test readers):

| Reader | Path / store read | Key and shape | Age bound today |
| --- | --- | --- | --- |
| Run trace / events API | `GET /api/runs/{id}/events` (`api_run_events.go`) -> runtime verified archive `ReadRunEvents` -> `Store.ListEventsAfter` fallback | run id + seq, paged, default 200/max 1000, owner check via run | none; reads any age; archive path with incomplete-only hot fallback |
| Run acceptance synthesis | `SynthesizeRunAcceptance` -> runtime `ListTrajectoryEvents` -> verified archive/`Store.ListEventsByTrajectory` fallback (newest 10,000 window, limit 3000) | owner + trajectory id, newest window | none by age, window-bounded; archive path with incomplete-only hot fallback |
| Texture workflow verifier | `textureowner/texture_workflow_verifier.go` -> `ListTrajectoryEvents`/`ListEventsByTrajectory` (limit 2000) | owner + trajectory | none by age, window-bounded; archive path with incomplete-only hot fallback |
| Passivated conversation carry | `LatestActorRunMemoryEntries` -> runtime verified archive run-record stream + run-memory reader -> hot `carryCandidates`/`ListRunMemoryEntries` fallback (`run_memory.go`, `run_memory_carry.go`, `historycatalog/run_records.go`, `historyread`) | owner + computer + document agent; newest completed/passivated run in shared copy/order rules | 30 d cap on new carry slots; older rows pinned by holder safety; verified archive path with incomplete-only fallback, so the carry reader remains a live hold while its fallback/system retirement selection stays hot |
| Run memory for live/resumed/finished runs | `ListRunMemoryEntries` callers (`run_memory.go`, `rlm_reduce.go`, `management_controller.go`, `desk_shots.go`, `texture_frame.go`, `texture_lifecycle_api.go`, `research_brief.go`) | owner + run id | run-memory rows have verified archive reader (`ReadRunMemoryEntries`, runtime `ListRunMemoryEntries`) with incomplete-only fallback; `store/lifecycle.go` source-run memory remains an explicit hot hold inside its atomic transaction |
| Agent run-memory cursor | `ListRunMemoryEntriesForAgent` / `MaxInboxCursorForAgent` (`rlm_reduce.go` inbox cursor, runtime `runtimeCursorStore`) | owner + agent + kind/channel | no age bound (cursor kind); verified archive reader (`ReadRunMemoryEntriesForAgent`, runtime `MaxInboxCursorForAgent`) with incomplete-only fallback; hot store cache remains fallback for direct store callers and incomplete coverage |
| Model / search provenance | `ListRunEventsOfKind` (`model_provenance.go`, `learning_record.go`) | owner + run + kind (`model.served`, `search.served`) | document lifetime; archive path with incomplete-only hot fallback |
| Search run summary | `search_run_summary.go` -> `ListRunEventsOfKind(loop.started)` | owner + run | any age; archive path with incomplete-only hot fallback |
| Live WebSocket catch-up | `live_ws.go` -> `ListEventsByOwnerAfter` | owner + stream_seq, page 500 | unread past sequence; no age bound; archive path with incomplete-only hot fallback |
| Costs / Texture owner events | `apihandler/costs.go`, `textureowner/texture.go` -> `ListOwnerEventsNewest`/`ListEventsByOwner` | owner, newest limit | newest window, no age bound; archive path with incomplete-only hot fallback and handler fallbacks when Core/owner-event wiring is absent |
| Compaction summary | `run_memory.go` serialize run event ledger -> `ListRunEvents` (`ListEventsAfter`, limit 500) | run id | any age (retention doc); reads through runtime archive `ListRunEvents` when covered, incomplete-only hot fallback |
| Run-memory retirement selection | `store/run_memory_retire.go` -> `carryCandidates`/`selectRunMemoryPlan` | owner + computer + agent + run groups | live write authority; stays hot and recorded retire ops apply to archive reads |
| Runtime observability | `internal/storecomposition`/`internal/storetables` | tables/kinds | on request |

**First concrete reader:** the run trace / run events API
(`GET /api/runs/{id}/events` -> `Store.ListEventsAfter`) was the first reader
moved behind an archive `history.Read`: one run id and a monotonically paged
sequence, owner-scoped through the run record, read-only, and used by the trace
export. Its archive key is `(computer, run_id, after_seq)` and its response
shape is an ordered page. Acceptance synthesis and the workflow verifier
followed for trajectory-wide ordered ranges and a fixed window definition;
run-memory and passivated carry followed with the write-path retirement rule
and holder-safety invariant preserved in the shared store selection helpers.

That move is implemented in the later working-branch work (§5), not in the
original yellow slice: the guest catalog, opaque host lookup and verified
`history.Read` read sealed tape (including cold-tiered segments) and are
tested for byte/field parity with the hot store on production-schema fixtures,
including cold/hot segment boundaries, duplicate legacy rows, recorded
retirements and missing/corrupt refusal. No live activation or deployment is
claimed.

## 4. Experiment claim for the future offline sealed measurement

Claim file:
[`docs/calibration/claims/20261227T1520Z-paper-offline-sealed-measurement-attribution.md`](../calibration/claims/20261227T1520Z-paper-offline-sealed-measurement-attribution.md).

It is recorded before the evidence exists. The future test is one complete
`cmd/choir-store-measure` JSON report from an isolated sealed Paper snapshot
copy: exact page/byte reconciliation, and logical payload shares of
`choir.event`, `choir.source_ref`, `choir.texture_revision` and
`run_memory_entries` together above 50% of all logical payload bytes. It makes
no growth claim from one reading and no physical kind-size claim. It is settled
only by the filed report, not by this code change.

## 5. Redesign mechanisms implemented on the working branch (not activated)

The combined storage redesign is implemented as separate, tested packages on
one working branch before any PR. None is wired into production boot, a host
route, a deploy or a live computer; no live Paper data was read or changed.
Unknowns remain retained and there is no generic deletion or irreversible
cutover.

### Guest history catalog and opaque host lookup

- `internal/historycatalog` is the guest-owned SQLite catalog keyed by
  `(kind, schema, computer, owner, stream key)`, op ordinal `(tape_seq,
  op_index)`, logical stream sequence and verified tape steps. Each tape step
  records the canonical event id/digest, previous head, signed event-head
  receipt digest, both projection pin receipt digests, op count (including
  batches with no matching stream rows) and unreadable marker; steps must be
  contiguous from sequence 1 with exact previous-head lineage. Coverage is the
  contiguous verified step range through the exact requested head digest. An
  entry records both pin receipt digests and is stored only after both
  receipts verify (including batches that yield no entries for a stream). The
  guest stores one opaque handle and never a host path, segment number or
  offset. Statuses are distinct: `ErrIncomplete` (gap/lower head/unverified),
  `ErrAbsent` (verified coverage, no entry), `ErrForbidden` (wrong
  capability/owner/computer) and `ErrUnavailable` / `ErrCorrupt` for tape
  failures. A lost catalog is rebuilt only from verified signed records into a
  new file; an existing catalog is never overwritten.
- `internal/historyarchive` is the disposable host index: opaque handle ->
  locator only (no logical identity, owner, key or plaintext). The production
  handle is derived from the canonical event digest (shared by every op in
  the batch); the host route accepts only that handle and the authorized
  computer id, resolves the locator from the canonical append receipt when a
  local index file is missing, reads the sealed event, encrypted payload and
  both pin receipts through `tapestore.Reader` (including cold-tier fetch),
  verifies digests and signed receipts with the platform key resolver, and
  returns the payload still encrypted. The host index file holds only handles
  and physical locators and rebuilds deterministically to identical handles.
  Sealing/rotation/cold tiering changes only locators.
- The production guest integration is in `internal/store/projection_history.go`,
  `internal/historyread/producer.go`, `internal/historyread/backfill.go`,
  `internal/historyread/catchup.go`, `internal/historyread/transport.go` and
  `internal/autoputer/history_archive.go`:
  every finalized guest projection event (live apply, replay and catch-up)
  wakes a store-installed `ProjectionHistoryNotifier` after commit. Canonical
  writes never perform external HTTP or wait for catch-up: the notifier only
  sets a coalesced wake for the one lifecycle-managed `historyread.CatchUpWorker`.
  Autoputer builds the guest catalog, real `historyread.RunHistoryReader`,
  authorized opaque HTTP transport and that one worker during runtime
  construction (no fake injection), starts it asynchronously after boot replay
  (never before `rt.Start` and with no startup network wait) and closes
  (cancels and joins) it before closing the catalog. The worker resumes from
  the catalog's durable verified cursor, reads the exact projection head, and
  catches up through the host replay page and verified opaque lookup; a commit
  during a paused fetch leaves a wake and the drain re-checks the head until it
  exactly matches, so missed wakes and replay apply are safe and idempotent.
  The producer verifies the event-head receipt and opaque host record, both
  signed projection pin receipts (even for batches with no matching rows) and
  decrypts the private batch on the guest, extracts run/trajectory/owner event
  rows, and records entries and one tape step atomically. The guest catalog
  keeps a durable verified cursor updated in the same transaction as each
  step and invalidated by SQLite triggers on any out-of-band tape-step or
  entry mutation; `Open`/`Rebuild` validate the full contiguous prefix once,
  while `LastTapeStep`, `TapeCoverageStatus` and `CoverageStatus` use the
  cursor and primary-key/indexed step checks instead of scanning the prefix
  per read. A missing/invalidated cursor, gap, broken lineage, conflicting or
  replaced step, or cursor/digest disagreement is refused as corruption.
  Readers moved onto the verified archive when coverage is complete through
  the exact projection head: `GET /api/runs/{id}/events`, run-kind reads
  (model provenance, search summaries, learning telemetry), trajectory reads
  (run acceptance, Texture workflow verification), owner catch-up/newest reads
  (live WebSocket catch-up, cost anomaly, Texture diagnosis, API costs),
  run-memory and agent-cursor reads, the runtime max-cursor path, and
  passivated conversation carry. Carry reads the verified run-record stream
  (`history_catalog_run_records`, with its own legacy-catalog `ErrIncomplete`
  marker) and verifies latest tombstones/invalid bodies before applying the
  shared store copy/state/order rules and reading verified run-memory rows; a
  newest cursor-only run falls through to the next older source exactly as the
  hot reader does. All fall back to the complete hot store only on incomplete
  coverage; unavailable or corrupt archive data is a visible refusal, and a
  malformed head is never presented as an exact coverage target. Each
  historyread page deduplicates
  lookups by opaque handle (ops of one projection batch share one handle) and
  holds at most one verified host record at a time before releasing it and
  restoring the page order. The host disposable index retains at most 128
  locators per computer and 256 computer slots (least recently used eviction);
  older handles resolve again from the canonical append receipt and tape.
- Tests cover verified-receipt-only writes, contiguous coverage and lineage,
  gaps, wrong head digest, empty-for-stream and multi-op batches, signed
  event-head receipts, wrong owner/computer/capability, opaque-handle
  vocabulary, cross-computer refusal, bad signatures, missing/cold/unavailable
  tape, corrupt records, lost-host-index and lost-guest-catalog rebuild,
  runtime-construction path parity across pagination, replay apply producing
  the catalog through the asynchronous worker, hot and cold-tiered tape reads,
  tape/index/catalog corruption visible refusal and recovery, mutation cursor
  invalidation and open/reopen validation, indexed query plans for ordinary
  reads, bounded host index retention, same-handle page dedup, paused fetch
  versus committed writes and runtime readiness, interrupted catch-up restart
  from the durable cursor, passivated carry parity including cursor-only
  fall-through, recorded retirement, incomplete fallback and corrupt refusal,
  runtime cursor-cache parity and legacy run-record marker refusal, and never
  leaking plaintext, logical identity or host vocabulary through the host
  index/route.

### Run-events reader and duplicate migration

- `internal/historyread` moves the first concrete historical reader,
  `GET /api/runs/{id}/events`, onto the catalog and sealed tape. It preserves
  legacy pagination (after/limit, default 200, max 1000, one-past-lookahead
  `next_after`, seq then stream_seq order) and byte/field parity with
  `Store.ListEventsAfter` on a real production-schema store whose events are
  split across `og_objects` and `choir_events` with a duplicate legacy row.
  Every returned record is independently re-verified by the guest: digests,
  both receipts, canonical event digest, projection batch scope, guest-key
  decryption of the private payload, object body digest and exact revision
  identity. Incomplete coverage, unavailable tape and corruption are visible
  refusals; a verified empty window is distinct from incomplete.
- `PlanRunEventMigration` plans migration from both legacy table labels with
  deterministic dedup (the `og_objects` copy wins, matching `unionEvents`),
  counts duplicates by source, refuses conflicting duplicate bodies/ordinals,
  requires one tape binding per planned event with both receipts, and never
  edits or deletes store rows.
- The API handler takes an optional dependency-injected `RunHistoryReader`.
  When installed and covered through the projection head it serves sealed
  tape; incomplete coverage falls back to the complete hot store for
  reader-first rollout; unavailable/corrupt archive data returns HTTP 500
  rather than an empty page. Autoputer installs the real reader in runtime
  construction on the working branch; no deployed process has been proved
  with it.

### Content sharing and retained dependency controls

- `internal/contentmanifest` writes immutable content blocks once by SHA-256
  and describes revisions as ordered manifests. Two revisions sharing a block
  write the block once; reads verify only the blocks named by the manifest and
  refuse missing or corrupt blocks or tampered manifests. There is no delete
  method. `sql.go` now adds the guest-store tables (`content_blocks`,
  `content_manifests`), owner/computer-scoped write-once and verified
  reconstruction helpers, the canonical body reference schema, and exact
  JSON-content-block splitting (`SplitRevisionBody` keeps every original byte
  in order).
- **Integrated into actual derived storage and reconstruction:** `store`
  installs an opt-in `objectgraph.BodyCodec` only when a store copy carries
  the explicit `content_sharing = texture_revision_manifests_v1` marker.
  `EnableTextureContentSharing` (isolated copy/tests only; production boot
  never calls it) creates the tables, marks the copy, migrates existing inline
  `choir.texture_revision` object bodies to references and installs the codec.
  Live projection (`finalizeBatch`/`projectObject`) and replay project
  revision bodies into shared blocks in the same transaction as the object
  row; direct unbound writes do the same through `SQLStore`. Object headers
  keep the canonical body content hash and the tape still carries the
  original canonical revision body; the codec changes only derived
  `og_bodies.body` bytes. Every read reconstructs exact original body bytes
  and verifies reference owner/computer/object binding, manifest digest,
  each block digest/length, total length and the object content hash.
  `texture_source_set_retire.go` and `object_graph_fingerprints.go` decode
  through the same helper. Cross-owner copies store separate block/manifest
  rows. The raw SQL readers outside the objectgraph decode through the same
  verified helper: the logical witness (`objectgraph.WitnessLogicalTables`
  DecodeRow) restores canonical body bytes before hashing and refuses corrupt
  blocks; vocabulary migration, the serving/replay fences, revert, and residue
  import decode before parsing and re-encode through the active codec when
  writing, preserving reference bytes on revert; offline logical measurement
  reconstructs shared references for per-kind body bytes while counting
  stored-column bytes separately in its exact denominator and refusing missing
  content tables or corrupt blocks. Production-schema tests cover parity,
  live/replay parity, restart, cross-owner refusal, interrupted
  write/migration rollback, isolated migration restore/rollback,
  physical-vs-logical cost
  ([`content-sharing-costs-2026-12-27.json`](../evidence/content-sharing-costs-2026-12-27.json):
  20 revisions 1,105,615 inline logical bytes to 644,668 shared logical bytes;
  1,753,088 to 1,384,448 packed state.db bytes), shared-body witness/logical
  parity and corruption refusal, vocabulary migration/fence/revert byte
  parity, residue canonical export, and offline measurement shared-vs-inline
  parity.
- `internal/retentiondeps` is the retained dependency ledger. A block or
  record cannot be logically retired while any live dependent references it,
  an unknown node or unresolved dependency exists, or an explicit hold is set.
  Retirement is only a ledger mark with a receipt and deletes no bytes, rows
  or tape.
- **Integrated retirement planning:** `internal/retirementplan` turns actual
  guest content manifest/block rows (`NodesFromContentStore`) into the
  retention ledger and combines it with the evaluated
  `storagelifecycle` declaration/inventory and a private audited consumer
  inventory (`auditedReaders`; `KnownReaders` returns a copy) bound by a
  source-audit test to real hot-reader call sites, including
  `run_memory.lifecycle_source` and `run_memory.retirement_selection`. Any
  unknown, live or unsupported reader, unaudited kind, unproved caller-supplied
  `supported` override, unknown lifecycle reader/dependency/privacy/lookback/
  restore field, retain retention, live dependent or unresolved dependency
  blocks the plan; `PlanEvaluated` consumes the existing
  `storagelifecycle.Evaluation` authority directly and refuses invalid or
  missing kinds. Only an allowed plan marks the ledger node logically retired
  with a receipt. Production retirement loops are not switched to it; no data
  is deleted and live retention is unchanged.

### Atomic cursor incremental replay and fixed-head clock witnesses

- `internal/editorial` maintains a SQLite editorial projection (schema v3) of actual
  Autopaper projection batches (`computerevent.ProjectionBatch` object/edge
  ops carrying production `choir.publication`,
  `choir.publication_version`, `choir.artifact_manifest`, `choir.wm_event`,
  `choir.wm_settlement` and `choir.wm_citation` objects). An Apply batch
  writes events, recomputes only affected publications in canonical
  `(sequence, op_index)` order, and updates the cursor in one transaction.
  A conflicting duplicate or injected mid-apply failure rolls back everything;
  identical duplicate delivery is idempotent; out-of-order arrivals (including
  a delayed older revision after newer) produce the same witness and cursor
  identity as full reconstruction and rebuild. A witness is fixed to the
  exact applied head/digest and source epoch (stale/future heads, stale
  cursor/digest and changed epochs refused), explicit clock, calibration,
  eligibility, section filter and an immutable scores-file snapshot. The
  scores overlay carries exact bytes, SHA-256 identity, mtime and source;
  `internal/frontoverlay` is the one parser and section resolver shared with
  `internal/platform`, so a fresh overlay overrides prominence, promo and
  resolved sections identically, while missing, stale (>24h at the explicit
  clock), corrupt or wrong-version overlays are ignored as a whole and
  recorded by status/SHA. Prominence reports its source (`manifest`,
  `score_file` or `absent`); explicit zero and absent scores stay distinct;
  each world-machine prominence forecast binds only to its exact
  source-revision key (a queued old revision cannot inherit a later forecast);
  revision supersession, forecast settlement/supersession/expiry boundaries,
  merge/withdrawal/private/owner-mode/tombstone/owner-allowlist exclusions,
  ordered production routes, revision identity, score/score basis and rendered
  historical references are deterministic. The witness builds production
  front rows and calls `frontrank.RankScored` (no second ranker); every known
  publication is either included or has an explicit exclusion reason, with
  non-members of a section filter excluded as `section_not_member`. A lost
  projection rebuilds from the event log (`FullWitness`, `Rebuild`,
  `RebuildWithEpoch`), and `MigrateRebuildDerived` rebuilds derived state in
  an isolated copy. Incremental world-machine dependencies are indexed
  (`editorial_event_docs`, `editorial_wm_refs`, plus document indexes): one
  forecast, settlement, citation or unrelated edge materializes only the
  publications whose document owns the changed object instead of every
  publication, and settlement/citation reads join indexed references instead
  of scanning all world objects per publication. Work-count tests pin the
  exact materialized publication set and prove full reconstruction/rebuild/
  isolated-derived parity. Production parity tests compare a disposable
  production-schema PostgreSQL fixture (`ListFrontStoriesInSection` pages with
  `frontrank.RankScored`, including bounded pagination, section filtering,
  stale/missing overlays, explicit zeros, manifest supersession and an
  explicitly merged same-event duplicate) with incremental/full/rebuilt/
  isolated-migrated witnesses at the same head, clock and immutable score-file
  identity, plus a production-schema SQLite (`store.OpenFresh`) fixture.

### Version fence and isolated migration rollback

- `internal/versionfence` refuses unknown kind markers, unknown schemas,
  markers requiring a newer reader, store floors above the reader epoch, and
  restores that omit snapshot identity/head or name another head/computer,
  with pre-replay checks. It also reads the real store/workspace boundary
  (`StoreFenceFromStore`, `SnapshotRefFromStore`,
  `RestoreManifestFromStore`, `CheckStorePath`, `CheckRestorePath`):
  store_meta schema/content-sharing markers, persisted receipt epoch and
  floor from the sidecar, and the single projection-head row as the exact
  snapshot reference. A production-schema disposable fixture proves the fence
  and real store open/reopen agree across an isolated migration and rollback:
  valid boundaries pass; future schema, unknown content marker, missing
  content table, future floor/receipt, missing/ambiguous projection head and
  wrong snapshot identity/computer/head/sequence refuse; migrated shared
  revisions reopen with exact byte parity and rollback restores exact original
  bytes and fingerprint. The store schema marker (legacy migratable v1 and
  current v2; general schema epoch 7, shared-body content marker minimum
  reader epoch 8) is separate from the persisted writer receipt: a
  prior-writer receipt at or below the reader is a safe legacy upgrade, a
  future receipt/floor refuses, a nil registry returns `ErrMalformed`, and an
  empty `content_sharing` marker is malformed. `store.Open`/`Reopen` and split
  recovery enforce the real boundary read-only before split/DDL/receipt/floor
  mutation (preserving genesis, legacy v1 and interrupted split recovery);
  `updater.Apply`/`restorePrior` enforce it before staging/swapping/restart;
  boot snapshot restore stages state/partitions and verifies markers, exact
  snapshot identity/head and captured `StoreFloor` before touching the live
  store, and staged rematerialize checks the live store before staging.
  `EnableTextureContentSharing` writes the permanent minimum shared-reader
  epoch (`storeschema.SharedReaderEpoch = 8`, distinct from the general
  schema `Version = 7`) before its marker/tables/first shared reference, so
  real epoch-7 binaries without the shared-body reader refuse at `CheckFloor`
  before opening SQLite or touching shared data. `store.Open` raises that
  floor from a restored/imported shared marker before opening SQLite; the
  snapshot producer captures at least the shared floor; boot and staged
  restore carry the captured minimum (and marker-required shared floor) into
  the restored workspace before the first shared reference; builder/capsule
  releases declare `storeschema.ReaderEpoch() = 8` so the updater refuses an
  older epoch-7 release on a floor-8 shared store while normal inline
  receipt-7 downgrade still works; and the vmctl recovery verifier refuses a
  guest reporting a store floor above this host's reader epoch before route
  publication. Boot restore uses a durable journaled staged swap
  (`internal/store/restore_swap.go`, recovered before store open in
  `autoputer.Run`, `store.Open` and `materializeProjectionBaseIfNeeded`):
  state + WAL/SHM + partitions + floor move as groups with backups kept until
  `Reopen` succeeds and the journal commits, rename errors (including WAL/SHM)
  are returned and rolled back, and every interrupted step recovers to exact
  original or complete committed new state/partitions/floor. Local disposable
  production-schema fixtures prove caller refusals leave original and running
  state untouched, old/current/reopen/snapshot+tail controls, the crash matrix
  at every rename/floor/commit step, preserved backups on Reopen/rename
  errors, and partition/state parity. The fence is still not deployed or
  proved live. The vmctl guard checks observed guest floors, not arbitrary
  guest data images before boot.
- `internal/isolatedmigration` copies a sealed production-schema store into a
  fresh workspace, leaves the source untouched (verified by hash and logical
  table fingerprint), runs a migration only on the working copy, records
  before/after evidence, and rolls back to exact original bytes and
  fingerprint while keeping the original backup and moving migration sidecars
  into evidence (nothing deleted). Tests cover applied, failed and refused
  rollback cases.

### Archived-receipt locator recovery, run-memory archive readers and damaged-catalog startup (2026-12-27)

Completed after the first-slice changes: `platform.Service.LookupHistoryRecord`
resolves an opaque handle whose canonical append receipt moved to S3 through
the existing `computer_event_receipt_archives` span and attached cold fetcher,
verifying object SHA-256/size/row count, the exact archived row, the expanded
signed EventHeadReceipt (id, sequence and scope included) and both pin
receipts before returning the encrypted record. The archive object checksum is
computed by streaming exact bytes in fixed-size chunks (no `os.ReadFile`
allocation), and the gzip JSONL scanner checks the lookup context per
decode/visit; cancellation returns the context error, size/digest mismatch is
corrupt and missing/unreadable is unavailable. It reads one archive object per
locator resolution, does not rehydrate/write hot receipt rows, refuses missing
or corrupt/tampered archives visibly, preserves eviction and cold-restart
behaviour, and refuses a corrupt persisted host index. The guest catalog adds
run-memory records and recorded retirement ops (`history_catalog_run_memory`,
`history_catalog_run_memory_retires`, `_retire_keeps`) with a schema marker so
legacy catalogs return `ErrIncomplete`; the reader verifies decrypted
projection entries and retirement state, and runtime paths for run memory,
agent cursors and compaction-summary event ledgers use it with incomplete-only
fallback. A damaged catalog at startup installs a refusing reader so historical
reads fail visibly while boot and canonical writes remain available.
Passivated carry and the runtime max-cursor path now use verified archive
readers with incomplete-only fallback (both remain live holds because of that
fallback and direct-store/retirement-selection paths). Lifecycle-transaction
source-run memory, run-memory retirement selection as live write authority,
the hot inbox-cursor cache for direct store callers and handler fallbacks
without Core/owner-event wiring remain explicit dependency holds (details,
real call-site inventory and audit in the 2026-12-27 change entries
`host-locator-s3-receipt-recovery-and-run-memory-archive` and
`history-reader-carry-and-consumer-retirement-gate`).

## 6. Remaining limits and what is not built or activated

- No live activation or deployment: the guest integration is built and
  tested locally on the working branch only; nothing is deployed to the Paper
  or staging, no live catalog is built on a production computer, no host
  index file is created on a host, and no deploy/CI/live proof exists. Live
  activation, retirement, migration and deployment remain on hold.
- Run-events, run-kind, trajectory, owner-event, run-memory, agent-cursor,
  runtime max-cursor, passivated-carry and compaction-summary event-ledger
  readers have verified archive paths wired through runtime
  construction/injection; incomplete coverage alone falls back to the complete
  hot store. All still remain live holds while that fallback or a direct-store
  path reads hot rows. Explicit dependency holds remain on the hot store:
  `store/lifecycle.go` source-run memory inside its atomic lifecycle
  transaction, run-memory retirement selection as live write authority, the
  hot inbox-cursor cache for direct store callers, and handler fallbacks
  without Core/owner-event wiring.
- Host index loss rebuilds a requested handle from the canonical append
  receipt, event, payload and receipts, now including append receipts moved to
  S3 by the existing receipt archive: recovery reads the event sequence, one
  covering archive span, one fetched object (SHA-256/size/row count verified)
  and the exact signed archived row without rehydrating hot rows. A missing
  archive object refuses unavailable and corruption/tampering refuses corrupt.
  The host index file is written when first created rather than on every new
  handle (later handles resolve lazily while the process lives and rebuild
  from the append receipt/archive after restart); each independent locator
  resolution fetches its one archive object (no archive-object cache). The
  in-memory disposable index is bounded to 128 locators per computer and 256
  computer slots, so a long caught-up history evicts old locators and
  re-resolves them. Catch-up is asynchronous: the catalog may lag the
  projection head during a backlog, readers fall back to the complete hot store
  only while coverage is incomplete, and no latency or live backlog measurement
  exists. A damaged/unopenable catalog at startup installs a refusing reader
  for historical reads while boot and canonical writes remain available. The
  worker classifies corruption, conflict and forbidden catalog/head state as
  wait-for-next-wake rather than retrying in a loop; a repaired tape or
  corrected head needs a new wake (commit or restart). All malformed source
  record, canonicalization, digest, scope, stream identity and entry
  validation failures in the producer and backfill now wrap a permanent
  catalog error (and target/head conflicts `ErrConflict`) so they are never
  retried as transient; malformed replay page JSON/type decode errors are
  permanent too. Unreadable sealed projection batches are classified through
  the same private/sealed/JSON-syntax rule as
  `computerevent.resolveProjectionBatch`, so backfill with `Batch: nil`
  records a zero-op unreadable step (coverage still refuses; no entries are
  fabricated) while public broken payloads, validation failures and claimed
  unreadable batches that replay authority would refuse fail closed as
  `ErrCorrupt` with no step. Readers normalise a catalog's known unreadable
  step from `ErrIncomplete` to a visible `ErrCorrupt` refusal, and runtime/API
  history fallback requires `ErrIncomplete` alone (never when corruption,
  conflict, forbidden or unavailable is also named), while ordinary
  behind-head coverage and legacy run-memory marker incompleteness still fall
  back to the complete hot store. Catalog `Open` still
  scans the verified step prefix once for validation, so open cost is linear
  in step count even though ordinary reads are bounded and indexed. The guest
  catalog remains one SQLite connection, so concurrent worker writes and route
  reads serialize on it; pre-run-memory catalogs report run-memory coverage
  incomplete until a verified rebuild.
- No generic horizon deletion, horizon event, retirement loop integration or
  reader-first production reclamation. Retention declarations for existing
  kinds remain unclassified/retain and the reader/privacy/dependency inventory
  is unknown/retained except where declared. `retentiondeps` and the new
  `internal/retirementplan` are not wired into existing retire ops; existing
  retirement loops are untouched and no live reclamation is activated. The
  planner's private consumer inventory is source-audit bound to real call
  sites and fails closed on unaudited kinds and unproved supported claims;
  lifecycle transaction source-run memory and retirement selection are
  explicit live holds, so no real kind is eligible for execution.
- Content manifests are integrated into the opt-in derived representation and
  projection replay on an isolated production-schema copy, with exact byte
  and revision parity, cross-owner protection, interrupted-write/migration
  recovery, isolated migration restore/rollback and fixture cost evidence.
  Production boot has no activation, no live block-manifest writer or content
  migration has run. The raw SQL readers that previously read
  `og_bodies.body` directly (logical witness, vocabulary migration/fence/
  revert, residue import and offline logical measurement) now decode shared
  references through the verified helper and refuse missing/corrupt content;
  the retirement audit still marks them live hot-store readers, so retirement
  remains blocked. Any future cutover still needs activation authority,
  migration on an isolated copy, and the open content-table reader audit.
- Editorial projection/witness now replays production-shaped Autopaper
  projection batches, the shared `frontoverlay` scores-file parser/section
  resolver and production `frontrank.RankScored`, with disposable
  production-schema PostgreSQL and SQLite parity fixtures, but is still not
  wired to production boot/beats/front and no production database or read
  model migration is activated. The editorial projection schema advanced to
  v3 for the dependency indexes; old v2 projections are refused and rebuild
  from the event log. Isolated migration is proved on sealed SQLite fixtures,
  not the Paper store or a PostgreSQL copy. The scores overlay is replayed
  only when the caller supplies an immutable snapshot; production continues
  reading the live host file, and the front clock seam defaults to wall time.
- Version fence is verified at real isolated restore/reopen boundaries with a
  production-schema disposable fixture and is now enforced locally in
  `store.Open`/`Reopen`, split recovery, updater `Apply`/`restorePrior`, boot
  snapshot restore and staged rematerialize (fake/synthetic updater receipt
  fixtures without a state file keep their prior receipt/floor checks; the
  fence also reads real store markers when a state file is present). It is
  still not deployed or proved live; per-kind fence declarations beyond
  store/content markers are still absent. The permanent shared-reader epoch 8
  now separates shared-body stores from epoch-7 binaries; the vmctl recovery
  verifier guards observed guest floors against the host reader epoch but
  cannot inspect arbitrary guest disks before boot. Isolated migration and
  restore tests use production-schema disposable fixture copies, not the
  Paper store.
- No isolated sealed measurement of the Paper has been run; the claim remains
  open. Corpus typed Postgres tables, incremental world-machine aggregates and
  the new projection epoch for the Paper are not built or activated here.
- No independent two-seat review of the combined diff, no PR, no push to main,
  no deploy, no production data access and no deletion.

## 7. What remains of the original redesign beyond this branch (reconciled with code)

- **Opaque guest catalog and logical history identity.** Implemented in the
  working-branch §5 packages (`historycatalog`, `historyarchive`, `historyread`
  and production runtime wiring): the guest holds logical keys and opaque host
  handles only, and the host index maps handles to physical locators without
  logical identity or private keys. Remaining: no production activation or
  live backlog/latency measurement; catalog `Open` still validates the step
  prefix once; the guest catalog remains one SQLite connection.
- **Verified history.** Implemented for run events, run kinds, trajectories,
  owner streams, run-memory entries, agent/max cursors, passivated carry and
  compaction-summary event ledgers through the guest catalog and sealed tape,
  with byte/field parity, recorded retirements, incomplete-only fallback and
  visible refusal on unavailable/corrupt data on production-schema fixtures.
  Remaining: live activation/proof, and the explicit hot holds listed in §6
  (lifecycle transaction source-run memory, retirement selection, direct-store
  cursor cache and handler fallbacks). Byte parity with the projected row is
  still the precondition before moving another reader or retiring anything.
- **Restore and version fences.** The version fence now reads real
  store/workspace markers and snapshot identity/head and is proven on isolated
  restore/reopen fixtures; it is wired into local `store.Open`/`Reopen`,
  updater apply/recovery, vmctl recovery verification, boot snapshot restore
  and staged restore fixtures, with a journaled crash-safe boot restore swap.
  Shared-body content has its own permanent reader epoch above general schema
  Version, and boot restore carries the captured minimum into the restored
  workspace before the first shared reference. Remaining: not deployed or
  proved live; vmctl cannot inspect arbitrary guest disks before boot; per-kind
  markers beyond store/content are not declared; sealed-copy diagnostics refuse
  ambiguity rather than guessing.
- **Ranking parity at a fixed head and clock.** The editorial projection,
  cursor incremental replay, fixed-head clock witnesses, score overlay and
  production ranking parity fixtures are implemented in the working-branch §5
  editorial work. Remaining: not wired to production boot/beats/front, no
  production read-model migration or activation, and the live file/clock seams
  remain wall-clock/live-file defaults.
- **Archive byte parity before retention.** Verified archive reader paths exist
  for the readers listed in §3/§5, but retention is unchanged: no generic
  horizon deletion, no new retire op, no live reclamation, existing retire ops
  untouched, and real kinds stay retain/blocked by the audited consumer
  inventory. Widening retention still requires live archive parity proof and
  moving the remaining unbounded hot readers.
- **Content by hash and typed homes.** Texture revision content manifests and
  verified reconstruction, direct SQL reader decoding, offline logical
  measurement and isolated migration rollback are implemented on the working
  branch; typed corpus Postgres tables and production content migration remain
  not built or activated. Measurement is fixture-scale, not a Paper reading,
  and production boot never enables sharing.
