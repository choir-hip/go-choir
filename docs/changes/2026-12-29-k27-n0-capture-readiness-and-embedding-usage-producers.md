---
date: 2026-12-29
title: K27 N0 capture arrival/readiness and embedding usage producers in corpusd
class: red
---
What: Added host-authoritative K27 N0 producer tables (`capture_readiness`, `embedding_usage_records`, and detachable `embedding_usage_scopes`) and host-internal read routes in corpusd (`internal/platform`) plus single-call usage extraction in `internal/embedder`, supplying inputs toward `GAP-N0-1` and `GAP-N0-4` without touching `internal/newsroomfreeze` or `cmd/choir-k27-freeze`. `capture_readiness` records host-observed `ingested_at` on newly inserted `choir.web_capture` objects and immutable first-eligibility `ready_at` (`vector_stored`, `vector_refused`, or `owner_excluded`) at UTC microsecond precision atomically inside the `og_objects` and `vec_captures` write transactions via PostgreSQL `SAVEPOINT` (isolating existing writes if `capture_readiness` fails, locking live non-private `og_objects` `FOR SHARE` in ascending `canonical_id` order in `writeCaptureVectorsWithSource`, and stably sorting `PutBatch` objects by ascending `CanonicalID` to eliminate multi-row lock-order inversion while preserving duplicate-ID order), with provenance, sanitized refusal class, `redelivery_count`, and an `owner_private` flag with zero raw private material; historic captures predating the seam keep `NULL` timestamps and report explicit `missing_observation` (including historic live public unembedded captures with no `capture_readiness` row, never conflated with tracked `waiting`) rather than fabricating readiness from `embedded_on`, `fetched_at`, or `og_objects.updated_at`. Read paths (`readyCaptures`, `ListCaptureReadiness`, `ListEmbeddingUsage`) never run DDL, `ListCaptureReadiness` fails closed on `to_regclass` query errors (returning an empty windowed page only when the table is genuinely absent), filters exclusively on explicit microsecond-ceiling half-open `ingested_since`/`ingested_until` and `ready_since`/`ready_until` clocks (rejecting ambiguous bare `since`/`until`), preserves immutable window evidence across later tombstones/supersessions with explicit `object_state`, enforces canonical Go `captureMetadataIsOwnerPrivate` privacy checks (including JSON-escaped labels), and reports strictly disjoint page buckets plus `missing_ingested_count`. `ReadyCapture` surfaces additive `ingested_at`/`ready_at`/`ready_reason` when observed, and `GET /internal/platform/vectors/capture-readiness` serves host-internal public-by-default readiness pages. `embedding_usage_records` preserves original single-call mixed-owner batching without multiplying model calls, recording one shared host cost row per embedder call (`mixed_scope = true`, empty `owner_id`/`computer_id` when mixed) and detaching private per-`(owner_id, computer_id)` item/byte/rune slices into `embedding_usage_scopes` (while retaining scoped single-item `attempt = 2` retries on fallback) so owner-scoped queries never disclose co-batched owners (`token_count_status = "shared_batch"`), registering a purge lifetime guard before re-validating live non-private `og_objects` membership in `embedCaptureBatchWithSource` (closing the paused-preparation purge gap) and atomically sampling microsecond timestamps and registering in-flight state under `usagePurgeMu` before input measurement or embedder I/O (serialized with monotonic export watermark advancement, `ceilMicrosecond` half-open boundary/cursor normalization matching PostgreSQL microsecond `TIMESTAMPTZ` across DB/JSON/NDJSON, and single-process purge), written non-blockingly via a mutex-synchronized bounded async writer with exact post-close/overflow drop accounting (`EmbeddingUsageDropped`, `EmbeddingUsageWriteErrors`), preserving server-reported tokens on HTTP 200 client-validation failures, reporting `reported`/`partial`/`missing` token counts without synthesizing omitted fields or failing valid vectors on malformed `usage`, with `batch_id`, retry `attempt`, `item_count`, `input_bytes`, `input_runes`, `latency_ms`, and normalized `error_class` with zero raw text, served host-internally at `GET /internal/platform/vectors/embedding-usage` with fail-closed finite-snapshot NDJSON export (`X-Snapshot-Until`, `X-Next-Cursor`, `X-Stream-Status`, `X-Usage-Write-Errors`, `X-Usage-Dropped-Records`, `X-Usage-In-Flight`, and streaming trailers that withhold `complete` on `ledger_loss`, `inflight_before_watermark`, or `window_not_closed`), bounded writer shutdown grace, and auto-generated non-empty `batch_id` on direct query/image calls. `PurgeAccountData` calls `PurgeCaptureReadinessOwner` and `PurgeEmbeddingUsageOwner` (both using consistent unqualified `to_regclass` namespace lookup and propagating catalog errors; single-process in-flight/async-queue barrier deletes `embedding_usage_scopes` rows and scrubs `owner_id`/`computer_id` on `embedding_usage_records` while preserving host cost totals and other owners' attribution); all three tables are registered in `unprovedpurge.PlatformKeys`.

Why: Freezing a real seven-day K27 N0 holdout window without future leakage or uncounted work requires host-observed capture arrival vs first-eligibility timestamps (`GAP-N0-1`) and durable per-call embedding usage, retry, latency, and failure accounting (`GAP-N0-4`).

Proof: Local uncached Go test suites across `internal/embedder`, `internal/objectgraph`, `internal/sourcegraph`, `internal/platform`, and `internal/unprovedpurge` against disposable PostgreSQL 17 + pgvector fixtures plus repo gates (not proved on staging or live Paper; awaits two-seat review and landing).

Replaced: Text-only `embed_gap` journal lines and day-granularity `vec_captures.embedded_on` as the only corpusd visibility into capture readiness and embedding work.

Undo: Revert this commit and drop `capture_readiness`, `embedding_usage_scopes`, and `embedding_usage_records` in the `graph` database; existing object graph, vector tables, and guest tapes are unaffected.

The usage export now intersects an explicit end with the finite snapshot
even when repeated reads advance the logical clock. The previous calculation
included one row at the excluded endpoint in a PostgreSQL fixture. The
focused bounds, watermark and registration race tests passed locally.
Red usage evidence boundary. No authority change or exception. Revert the
bounds change alone to restore the prior behavior without touching data.

The purge test now cancels its blocked embedder on early failure and
bounds the completion wait. The fixture hang guard and focused purge
race test passed locally. Yellow test change only, revert to undo.

### Committed visibility and single-object deletion

A host write clock could put a vector in an edition that could not see
it. The savepoint now stores the first outcome with a null ready_at.
After commit a single bounded update per batch confirms visibility.
Public vector ready_at is a conservative upper bound, sampled after the
commit. An unconfirmed outcome (including a crash between statements)
counts as missing. The private exclusion timestamp is diagnostic only.
Ingested_at remains the host ingestion observation. Neither that clock
alone nor a null confirmation admits a capture to an earlier edition.

A second fixture reproduced an orphan when the text index was offline.
DeleteObject now removes capture readiness in the object transaction,
independently of text indexing. A cleanup error rolls the deletion back.
The cutoff, early-delete and rollback controls failed before their
respective changes and passed locally with the readiness tests.
Red host evidence and deletion boundary. No new authority. Revert this
change to undo the writer and reader behavior. Exclude any observations
made under the earlier write-clock semantics from a prospective freeze.

The readiness reader now pages observed and historic keys
before loading metadata. Time windows visit only observed keys. A local
PostgreSQL control traversed seven mixed captures in pages of two and
checked that targeted key selection can use indexes with sequential
scans discouraged. It does not measure a production query plan or
latency. Revert the page query change to restore the full outer join.

Owner usage exports require the shared attribution table. Coverage is
computed only after successful iteration. An unbounded read advances
past new dispatches without accumulating artificial time on idle reads.
Pinned NDJSON pages reuse the initial flush. The missing-table and idle
clock controls failed before the fixes. The local embedding usage tests
passed after accounting for calls at the previous endpoint. Revert this
red evidence change to undo it. A process-local complete export is
insufficient for a multi-boot holdout.

### Scope changes and cursor plans

The moved-capture control returned zero rows on the old query. Discard
prior readiness on a scope change. Match owner, computer and capture on
the historical anti-join, joined evidence and vector confirmation. A
stale record cannot supply clocks in another scope even if cleanup failed.
Deduplicate at most two limited ID pages before metadata fetches.
An ordered readiness index carries the two clocks and privacy flag.
The periodic concurrent index builder creates a partial live-capture
scope index before building the Paper event index. A failed build can
leave slower plans until retry. Both builds run off the startup path.

The plan tests use 20,000 objects, 10,000 observations and no explicit
IDs on disposable PostgreSQL. Dense scopes can use the primary key
in cursor order. A selective clock, sparse gaps or private rows can
still require visiting many keys. No production latency bound follows.

Red change to host evidence and read isolation. No authority change.
Revert the scope and query commit to restore previous behavior. Indexes
can remain unused. Do not use pre-fix evidence across a scope change.

### Writer lifetime and scoped attribution

Before this change, a request without a lower bound or starting before
the current writer returned complete on a fresh Store in JSON and both
NDJSON modes. Expose coverage_since and X-Coverage-Since. Such exports
still carry available records but report before_writer_start unless
another loss or window error already applies. A consumer needs an
explicit since within this instance's lifetime. This cannot certify a
continuous multi-boot series or concurrent writers. A successful export
does not prove that the provider reported every token count.

Computer-only queries previously matched only direct records. Use
per-record scope probes for mixed calls and return scoped input totals
without disclosing combined tokens. Sparse scopes can still require
walking many time-ordered records. Check owner and computer both before
embedding and under the source lock before storing vectors. The old
preparation check accepted a moved capture. Confirm visibility on the
same host clock used by edition selection after the vector commit.
Store a missing observation on loss of confirmation rather than infer
an earlier time from a later scan. The front's owner setter normalizes
empty configuration to unrestricted. The digest binds that same set.

Red host usage, privacy and observation changes. No new grant, model
call, or guest write. Revert this commit to undo them. Exclude data
from affected windows from a verified freeze.

### Coverage interval contract

The local regression on fd96709049 returned complete on equal, inverted,
future and watermark starts, including JSON and both NDJSON modes. It
also certified an interval with no representable microsecond. Explicit
equal or inverted bounds now fail validation before export (HTTP 400).
A start at or past the effective upper bound after rounding leaves the
stream incomplete. Coverage can start at the writer start itself.

The JSON coverage_scope and NDJSON X-Coverage-Scope are writer_instance.
Do not accept these results as multi-process or cross-deploy proof.
A freeze spanning an overlap still requires independent continuity
evidence. This red change affects the internal usage evidence contract.
Revert this commit to restore the previous interval and response rules.

Explicit HTTP bounds now reject zero instants, repeated values, blank values
and malformed query encoding before reading usage. Previously an explicit
zero end selected the current watermark. Local regression reproduced HTTP
200 across JSON and both NDJSON modes. The producer still covers one writer
lifetime. Revert this validation commit to undo the stricter HTTP contract.
