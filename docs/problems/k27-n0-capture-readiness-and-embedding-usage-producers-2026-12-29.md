# K27 N0 lacks host-recorded capture arrival/readiness timestamps and durable embedding usage records (2026-12-29)

Standing: governing | kind: happened | settled-by: corpusd persists host-observed capture arrival/first-eligibility readiness (without fabricating historic timestamps) and durable per-call embedding usage/failure/retry records across all embedder paths, verified by uncached tests, repo gates, and two-seat review.

## Red-class mutation boundary

- **Mutation class:** red
- **Protected surfaces:** tape and evidence (host-side evidence telemetry in Store B), privacy (zero raw private material in readiness and usage records; fail-closed exclusion of `owner_private` captures; account-purge cleanup), provider/embedder accounting (every corpusd embedder call, retry, refusal, and failure recorded without duplicate calls).
- **Conjecture delta:** Persisting host-observed arrival and first-eligibility readiness timestamps (`capture_readiness`) plus durable per-call embedding usage/failure/retry records (`embedding_usage_records` with detachable private per-scope attribution in `embedding_usage_scopes` for mixed-owner batches) in `corpusd` closes `GAP-N0-1` and `GAP-N0-4` without duplicating capture payloads, fabricating historic readiness, or multiplying/duplicating embedder calls.
- **Evidence class:** uncached Go unit and PostgreSQL/pgvector integration tests on disposable fixtures, repo gates (`scripts/check-entries`, `scripts/check-doc-standing`, `scripts/check-guest-security-epoch`, `cmd/lockscope`), and two-seat code review (local only; staging/live proof awaits review and landing).
- **Heresy delta:** none. Canonical custody stays unchanged (`corpusd` remains sole writer of Store B capture/vector derived and host-observed telemetry; guest computers write no readiness or embedding usage rows; no new canonical copy of guest state).
- **Rollback:** Revert the commits and `DROP TABLE IF EXISTS capture_readiness, embedding_usage_scopes, embedding_usage_records` in the `graph` database. Existing `og_objects`, `proj_capture_*`, `vec_*`, and guest tapes are untouched; `ReadyCapture` additions are additive `omitempty` JSON fields.

## Problem

Freezing a real seven-day K27 N0 holdout window without future leakage or uncounted work is blocked on `main` (`4c813631ee`) by two corpusd producer gaps (`GAP-N0-1-CAPTURE-AVAILABILITY-TIMESTAMP` and `GAP-N0-4-EMBEDDING-USAGE-LEDGER` in `39704e2c38:internal/newsroomfreeze/gaps.go`):

1. **No host-recorded capture arrival (`ingested_at`) or first-eligibility (`ready_at`) `TIMESTAMPTZ` (GAP-N0-1):**
   - `vec_captures` (`internal/platform/vector_store.go:88-98`) records only `embedded_on DATE NOT NULL` (day granularity) and overwrites on re-embed; owner-private captures never enter `vec_captures`.
   - `proj_capture_resolution` (`internal/platform/capture_resolution.go:34-41`) records `resolved_at` only *after* the event layer resolves a capture.
   - `web_capture` metadata (`internal/platform/captures.go:53-83`, `internal/sourcegraph/attribution.go:108`) carries `published_at` and guest-claimed `fetched_at`, not host-observed ingestion time or vector-readiness time.
   - Backfilling `ready_at` from `vec_captures.embedded_on` or `og_objects.created_at` would fabricate historic readiness and risk future leakage.

2. **No durable per-call embedding usage, latency, retry, or failure ledger (GAP-N0-4):**
   - `vector_worker.go` logs periodic `op=embed_gap` text lines and in-memory `RetrievalMetrics` counters only (`internal/platform/vector_worker.go:84-90`, `internal/platform/retrieval_metrics.go:50`).
   - `internal/embedder/embedder.go:162-190` discards any server-reported `usage` block on `/v1/embeddings` responses and records no durable per-call receipt for batch calls, per-item fallback retries, input refusals, timeouts, rate limits, transport failures, or search/image query embeds.

## Failure list (written before code)

### GAP-N0-1: Capture arrival and first-eligibility readiness

- **R1 (Arrival vs availability separation):** Newly ingested public captures record host-observed `ingested_at` immediately (independent of guest-claimed `fetched_at` / `published_at`) with `ready_at = NULL`, `ready_status = "waiting"`, `availability_status = "waiting"`.
- **R2 (First eligibility — vector stored):** First durable vector write (`worker_fast`, `worker_backfill`, or `vector_import`) sets `ready_at >= ingested_at`, `ready_reason = "vector_stored"`, `ready_source`, and `ready_model`.
- **R3 (First eligibility — vector refused):** Permanent refusal (`embedder.InputRefusedError` -> `input_too_large`, or empty title+lead -> `empty_input`) sets `ready_at`, `ready_reason = "vector_refused"`, and sanitized `ready_error_class` with zero raw text.
- **R4 (First eligibility — owner-excluded & zero private material):** Owner-private captures record `ready_reason = "owner_excluded"`, `owner_private = true`, and zero raw private material (no title, URL, body, lead, or label strings). Default public readiness reads exclude them via both `owner_private` and canonical Go `captureMetadataIsOwnerPrivate` checks (fail closed if a capture later becomes private). **First eligibility vs later privatization:** a capture ingested public and later privatized *before* embedding records its first eligibility as `ready_at = GREATEST(privatized_at, ingested_at)`, `ready_reason = "owner_excluded"`, `ready_source = "object_update"`; a capture that already became `vector_stored` at `t1` and is privatized later at `t2` retains its immutable first-eligibility `ready_at = t1`, `ready_reason = "vector_stored"`, sets `owner_private = true`, is excluded from default public reads (`IncludePrivate = false`), and reports `availability_status = "excluded_private"` when queried with `IncludePrivate = true`.
- **R5 (Immutability under redelivery, re-embed, transient failure, tombstone):** Redelivery increments `redelivery_count` and `last_seen_at` without changing `ingested_at` or `ready_at`. Re-embedding or re-importing never overwrites first `ready_at`. Transient embedder failures and tombstones/supersessions never fabricate `ready_at`.
- **R6 (No fabricated historic readiness; explicit missing observations):** Historic captures in `og_objects` with no `capture_readiness` row (whether or not a prior `vec_captures` row exists) report `ingested_status = "missing"`, `ready_status = "missing"`, and `availability_status = "missing_observation"` (counted in `missing_observation_count`, never `waiting_count` — distinguishing absent observation from a tracked capture awaiting embedding). Re-embedding a historic capture that already had a `vec_captures` row does not fabricate `ready_at`. First-ever embedding of a historic capture records `ingested_status = "missing"` and `ready_status = "observed"`. `ReconcileCaptureIndex` never backfills `capture_readiness`.
- **R7 (ReadyCapture, authorization, purge):** `ReadyCapture` surfaces additive `ingested_at`, `ready_at`, `ready_reason` when observed and omits them when missing. `GET /internal/platform/vectors/capture-readiness` enforces `trustedInternalCaller` (403 otherwise), rejects bad params (400), excludes private rows by default, and supports deterministic pagination. Account purge removes owner rows and `unprovedpurge.PlatformKeys` includes `capture_readiness`.

### GAP-N0-4: Durable embedding usage, retry, and failure ledger

- **E1 (Single HTTP call with honest token reporting):** `embedder.Client.EmbedWithUsage` makes one HTTP POST to `/v1/embeddings`, returns server-reported `usage` (`Reported: true`) when present, and marks `Reported: false` when omitted (never fabricating tokens).
- **E2 (Full call-site coverage & unconfigured paths):** Every corpusd embedding path (worker fast/backfill captures, stories, takes, podcast transcripts, podcast clips, import sample, vector search, published ask, published search, image register/backfill/lookup) writes one durable `embedding_usage_records` row per invocation with non-empty identity (`record_id`, `batch_id` — auto-generated on direct query/image calls when omitted), `occurred_at`, `stage = "embedding"`, `shape`, `caller`, `embedder_unit`, `provider`, `model_hash`, `served_model`, `attempt`, `status`, `error_class`, `http_status`, `item_count`, `input_bytes`, `input_runes`, `prompt_tokens`/`total_tokens` (`NULL` when missing), `token_count_status`, and `latency_ms`. **Unconfigured embedder paths:** worker and import batch paths (`embedInputsBetweenWith`) record a durable `status = "failed"`, `error_class = "unconfigured"` row when `emb == nil`; interactive/optional retrieval paths (`SearchVectors`, `PublishedAsk`, `PublishedSearch`, `image_corpus`) degrade cleanly before attempting any embedder call when no embedder is configured and therefore emit no usage row.
- **E3 (Failures and retries):** Batch failure (`attempt = 1`) plus per-item isolation retries (`attempt = 2`, same `batch_id`) each emit their own durable row matching exact embedder calls. Refusals, 429, 5xx/4xx, timeouts, cancellations, decode errors, and transport errors map to normalized `status` and non-empty sanitized `error_class` with `token_count_status = "missing"`.
- **E4 (No raw private material & no failure cascade):** Raw input text, query text, and raw upstream error bodies are never stored. Ledger write failures never fail an embedding call or search; they log and increment an observable write-error counter.
- **E5 (Authorization, queryability, purge):** `GET /internal/platform/vectors/embedding-usage` enforces `trustedInternalCaller` (403 otherwise), validates filters (`since`, `until`, `limit`, `shape`, `status`, `after`), returns deterministic keyset-ordered rows, and reports missing-token counts. Both bounded and unbounded NDJSON exports surface `X-Usage-Write-Errors` and `X-Usage-Dropped-Records` and never signal `X-Stream-Status: complete` when `write_errors > 0` or `dropped_records > 0` (emitting `incomplete` + `X-Stream-Error: ledger_loss` instead). Account purge removes/scrubs owner-scoped rows and `unprovedpurge.PlatformKeys` includes `embedding_usage_records` and `embedding_usage_scopes`.
- **E6 (Mixed-owner dispatch preservation, detachable private attribution, lifecycle & in-flight/async purge, zero cross-owner disclosure):** Accounting MUST NEVER split or multiply upstream embedder calls. Mixed-owner capture batches keep the original single batched dispatch (`1` upstream invocation on success; `1 + N` with per-item scoped `attempt = 2` retries on refusal fallback). Each mixed call writes exactly one shared host cost row in `embedding_usage_records` (`owner_id = ''`, `computer_id = ''`, `mixed_scope = true`) plus detachable per-scope attribution rows in `embedding_usage_scopes (record_id, owner_id, computer_id, item_count, input_bytes, input_runes)` with zero raw text. Owner-scoped reads project only the queried owner's slice (`token_count_status = "shared_batch"`, `prompt_tokens = nil`, `total_tokens = nil`) and never disclose co-batched owners' identities, counts, bytes, or tokens. The async usage writer synchronizes creation/enqueue/flush/close with a mutex (never held across I/O or channel ops), prevents post-close worker starts or sends into exited workers, and accounts every drop. Account purge scrubs single-owner rows, deletes the purged owner's `embedding_usage_scopes` rows, and covers both async-queued and in-flight embedder calls (including fallback retries from pre-purge batches) without dropping shared host cost or disturbing other owners. `writeCaptureVectorsWithSource` transactionally checks live non-private `og_objects` (`FOR KEY SHARE`) so an in-flight vector batch never resurrects a purged capture in `vec_captures` or `capture_readiness`.

## Structural assessment (2026-12-29: mixed-owner batching vs purge)

Commit `be74d59e3a` resolved mixed-owner purge attribution by partitioning pending captures in `embedCaptureBatchWithSource` into one embedder request per distinct `(owner_id, computer_id)`. That violated the core accounting rule: **observability and purge attribution must never multiply upstream model calls** (`AGENTS.md`: no unnecessary extra model calls; one batched call per worker slice).

Changing the frame separates the two concerns:
1. **Dispatch layer (`vector_worker.go`):** Keeps original mixed-owner batching untouched (1 upstream call per batch of up to 32 captures on success; original `1 + N` single-item isolation fallback on refusal).
2. **Accounting & privacy layer (`embedding_usage_records` + `embedding_usage_scopes`):** Stores the shared invocation cost exactly once in `embedding_usage_records` with empty `owner_id`/`computer_id` and `mixed_scope = true`, while attaching private, detachable per-`(owner_id, computer_id)` item/byte/rune slices in `embedding_usage_scopes` (`ON DELETE CASCADE`). Unscoped host exports read `embedding_usage_records` directly (exact call and token totals, zero double counting). Owner-scoped queries join `embedding_usage_scopes` for only the requested owner and project only that owner's item/byte/rune counts with `token_count_status = "shared_batch"` (never disclosing co-batched owners' IDs, sizes, or combined token totals).
3. **Concurrent purge barrier (`PurgeEmbeddingUsageOwner`):** Registers the purging owner against all currently in-flight embedder calls and active async-queue items BEFORE flushing `embeddingUsageWriter` and executing `DELETE FROM embedding_usage_scopes` + `UPDATE embedding_usage_records`, guaranteeing zero post-purge owner rows even for calls in flight or queued when `PurgeAccountData` runs, while keeping host cost totals and other owners' attribution intact.

## Structural assessment (2026-12-29: serialization ordering & purge error propagation on `9ac9408d6e`)

Independent recheck of `9ac9408d6e` identified three shared-ordering / fail-closed defects:

1. **`FOR KEY SHARE` permits concurrent non-key updates (`vector_worker.go`):** PostgreSQL `FOR KEY SHARE` conflicts only with `FOR UPDATE` (`DELETE` / key changes), NOT `FOR NO KEY UPDATE` (`UPDATE og_objects SET metadata = ..., tombstone = ..., superseded_by = ...` via `PutObject`/`PutBatch`). On a historic uncatalogued capture with no `capture_readiness` row, a concurrent `PutObject` stamping `owner_private` (or `tombstone`/`superseded_by`) could race with `writeCaptureVectorsWithSource`, leaving a vector written for a private/tombstoned capture or losing `owner_private = TRUE` on the newly inserted `capture_readiness` row.
   - **Fix:** Upgrade the sorted-key `og_objects` lock in `writeCaptureVectorsWithSource` from `FOR KEY SHARE` to `FOR SHARE` (maintaining strict `og_objects` -> `vec_captures` -> `capture_readiness` lock hierarchy across `PutObject`, `PutBatch`, and `writeCaptureVectorsWithSource`). `FOR SHARE` serializes against both `FOR NO KEY UPDATE` and `FOR UPDATE`, ensuring PostgreSQL Read Committed EPQ re-evaluates updated `metadata`/`tombstone`/`superseded_by` if `PutObject` commits first, or forces `PutObject` to wait and then update the newly committed `capture_readiness` row if `writeCaptureVectorsWithSource` commits first.

2. **Non-atomic clock sampling vs in-flight registration (`embedding_usage.go`, `vector_worker.go`):** Direct `embedWithUsage` (and `embedInputsBetweenWith`) called `s.clockNow()` and `measureEmbedInputs` *before* acquiring `usagePurgeMu` to register in `usageInFlight`, and exports sampled `usageSnapshotWatermark()` *before* acquiring `usagePurgeMu` to count `usageInFlight`. A concurrent export watermark or purge could complete in the gap (or within the same microsecond), letting an earlier-timestamped record persist behind an export that already claimed `complete`, or escape an active purge.
   - **Fix:** Move time sampling, monotonic `usageWatermarkFloor` advancement, and `usageInFlight` registration/inspection atomically inside `usagePurgeMu` BEFORE `measureEmbedInputs` and before any embedder invocation across all paths (`embedWithUsage` and `embedInputsBetweenWith`). Any call registering before an export snapshot is guaranteed visible in `usageInFlight` (`inflight_before_watermark`); any call registering after an export snapshot is guaranteed `occurred_at >= effectiveUntil` (strictly outside `occurred_at < effectiveUntil`).

3. **Purge `to_regclass` error swallowing and schema namespace mismatch (`embedding_usage.go`, `capture_readiness.go`, `account_purge.go`):** `PurgeEmbeddingUsageOwner` (and `capture_readiness` via `purgeProjectionTables`) hardcoded `"public."` prefixes (inconsistent with unqualified DDL and `List*` `to_regclass` lookups via `search_path`) and silently ignored `to_regclass` query/scan errors (e.g., cancelled context or DB outage).
   - **Fix:** Both `PurgeEmbeddingUsageOwner` and `PurgeCaptureReadinessOwner` resolve tables with unqualified `to_regclass($1)::text` matching DDL/`search_path` and fail closed by propagating any `to_regclass` error.

### Additional failure-list items (written before code)

- **R8 (Concurrent `PutObject` privacy/tombstone serialization on historic uncatalogued captures):** A historic capture in `og_objects` with no `capture_readiness` row racing `writeCaptureVectorsWithSource` against concurrent `PutObject` (stamping `owner_private` or `tombstone = true`) must serialize cleanly via `FOR SHARE` in sorted `canonical_id` order: either `vec_captures` + `capture_readiness` are skipped entirely (when `PutObject` wins), or `capture_readiness` ends with `owner_private = TRUE` and default public `ListCaptureReadiness` returns 0 rows (when `writeCaptureVectorsWithSource` wins and `PutObject` follows). Never leaks a private capture or writes vectors after committed privatization/tombstone.
- **E7 (Atomic call registration vs export watermark & purge):** Under concurrent direct `embedWithUsage` calls and exports (even with frozen/same-microsecond clock and a hook simulating work before `measureEmbedInputs`), an export claiming `CoverageComplete == true` (`X-Stream-Status: complete`) MUST NEVER have any record later persist with `occurred_at < SnapshotUntil` (every call is either counted in `InFlightRecords > 0` or stamped `occurred_at >= SnapshotUntil`).
- **E8 (Purge `to_regclass` error propagation & namespace consistency):** `PurgeEmbeddingUsageOwner` and `PurgeCaptureReadinessOwner` return non-nil errors when `to_regclass` fails (e.g., cancelled context or closed DB) rather than silently succeeding, and operate cleanly on non-`public` `search_path` schemas.
- **R9 (Absent readiness row on historic unembedded live captures):** A live public `og_objects` capture with no `capture_readiness` row and no `vec_captures` row MUST report `ingested_status = "missing"`, `ready_status = "missing"`, `availability_status = "missing_observation"` (incrementing `MissingObservationCount`, not `WaitingCount`), cleanly distinct from a tracked capture that has a `capture_readiness` row with `ready_at = NULL` (`availability_status = "waiting"`, `WaitingCount`).

## Structural assessment (2026-12-29: unified precision, availability, and lock-ordering contract on `bb007fe625`)

Treating precision, availability, and lock ordering as one unified data contract on `bb007fe625` exposed three cross-cutting defects:

1. **Availability / fail-closed defect in `ListCaptureReadiness` (`capture_readiness.go`):** `captureReadinessTableExists(ctx)` returned only `bool`, silently converting DB/context errors on `SELECT to_regclass('capture_readiness') IS NOT NULL` into `false`. When `captureReadinessReady` was `false` and the caller passed any time window (`ingested_since`/`ingested_until`/`ready_since`/`ready_until`), `ListCaptureReadiness` treated that swallowed error as an absent table and returned `(empty page, nil)` (HTTP `200 OK`) instead of failing closed.
   - **Fix:** Return `(bool, error)` from `captureReadinessTableExists(ctx)`. `ListCaptureReadiness` propagates any catalog error (HTTP `500` fail-closed) and returns an empty windowed page ONLY when `(exists == false, err == nil)` proves the table is genuinely absent. Existing `readyCaptures` still degrades cleanly when `capture_readiness` is absent or unavailable.

2. **Precision mismatch between Go nanosecond request bounds and PostgreSQL microsecond `TIMESTAMPTZ` (`embedding_usage.go`, `capture_readiness.go`):** PostgreSQL stores `TIMESTAMPTZ` at integer microsecond resolution, and `pgx/v5` (`pgtype/timestamptz.go:171`) truncates sub-microsecond nanoseconds (`Nanosecond()/1000`) when binding parameters. Passing a raw sub-microsecond boundary like `T + 500ns` to PostgreSQL therefore caused `occurred_at >= T+500ns` to wrongly include `T` and `occurred_at < T+500ns` to wrongly exclude `T`, breaking half-open `[since, until)` partitioning and causing Go's `inf.startedAt.Before(effectiveUntil)` to disagree with PostgreSQL's `occurred_at < effectiveUntil`.
   - **Fix:** Normalize all persisted producer timestamps to UTC microsecond precision (`Truncate(time.Microsecond)`) and normalize all half-open lower/upper query bounds (`since`, `until`, `ingested_since`, `ingested_until`, `ready_since`, `ready_until`, and `snapshotUsageExport` watermark) via `ceilMicrosecond(t)` — the exact mathematical identity for integer-microsecond timestamps `x`: `x >= t <=> x >= ceil_us(t)` and `x < t <=> x < ceil_us(t)` — and normalize sub-microsecond keyset cursors `(x, id) > (afterAt, afterID)` to `x >= ceil_us(afterAt)`. This guarantees exact half-open `[a, b) ∪ [b, c) = [a, c)` partitioning with zero overlap/gaps and exact Go/PostgreSQL/JSON/NDJSON agreement on `snapshot_until` / `X-Snapshot-Until`.

3. **Multi-row lock inversion between `PutBatch` and `writeCaptureVectorsWithSource` (`objectgraph_store.go`, `vector_worker.go`):** `writeCaptureVectorsWithSource` locks `og_objects` `FOR SHARE` in ascending `CanonicalID` order (`A`, then `B`), while `PutBatch` iterated `batch.Objects` in caller order (`[B, A]`), acquiring `FOR NO KEY UPDATE` on `B` then `A` — creating a classic lock-order inversion deadlock (`40P01`) under concurrent reversed batches.
   - **Fix:** In `PutBatch`, copy `batch.Objects` and sort with `sort.SliceStable` by `CanonicalID` (`<`, matching `writeCaptureVectorsWithSource` byte order) BEFORE the `og_objects` upsert loop. `sort.SliceStable` enforces strictly ascending `og_objects` lock order (`A` before `B`) while preserving the exact relative order of duplicate `CanonicalID`s within a batch (last-write-wins, insert-then-update semantics, unchanged caller slice, unchanged public `PutBatch` behavior).
   - **Actual limits:** Lock-inversion freedom holds for all `corpusd` writers following the lock hierarchy `og_objects (ascending CanonicalID)` -> `og_lookup_keys` / `vec_captures` -> `capture_readiness` (`PutObject`, `PutBatch`, `writeCaptureVectorsWithSource`). Any future multi-row transaction that locks `og_objects` in non-canonical order or locks `vec_captures`/`capture_readiness` before `og_objects` would reintroduce inversion. Within one atomic `PutBatch`, `og_objects` upserts execute in stable `CanonicalID`-sorted order (preserving duplicate-ID order); callers must not rely on cross-ID statement order inside one batch transaction.

### Additional failure-list items (written before code)

- **R10 (Windowed `ListCaptureReadiness` fail-closed vs absent table):** When `captureReadinessReady` is `false` and a windowed `ListCaptureReadiness` call hits a `to_regclass` query error (e.g., cancelled context), it MUST return a non-nil error (and HTTP `500` on `HandleCaptureReadiness`), NEVER `(empty page, nil)` / `200 OK`; when the table is genuinely absent with a healthy DB, it returns `(empty page, nil)` without running DDL.
- **E9 (Microsecond half-open boundary & watermark exactness across DB, JSON, and NDJSON):** With rows persisted at exact microseconds `T0` and `T0 + 1us`, fractional boundaries `T0 + 500ns` (and `T0 + 1ns`, `T0 + 999ns`) MUST preserve exact half-open `[since, until)` semantics across PostgreSQL queries, JSON `ListEmbeddingUsage`, bounded/unbounded NDJSON exports, contiguous `[T0, T0+500ns) ∪ [T0+500ns, T0+2us)` partitioning (zero overlap, zero gap), sub-microsecond `after` cursors, and `snapshot_until` / `X-Snapshot-Until` agreement.
- **R11 (`PutBatch` lock ordering & duplicate preservation):** Concurrent multi-row `writeCaptureVectorsWithSource` (ascending `[A..F]`) racing against reversed `PutBatch` (`[F..A]` updating metadata/privacy/tombstone) MUST complete with zero deadlocks (`40P01`) and zero privacy leaks; a `PutBatch` with duplicate `CanonicalID`s (`[B1, A1, B2]`) MUST preserve relative duplicate order so `B2` wins in `og_objects` and `capture_readiness` without mutating the caller's slice.
- **E10 (Paused capture preparation purge barrier):** If `embedCaptureBatchWithSource` loads captures and reads bodies, pauses before calling `embedInputsBetweenWith`, and `PurgeAccountData(U)` completes while paused, resuming MUST NOT attribute any `embedding_usage_records` or `embedding_usage_scopes` row (or `vec_captures`/`capture_readiness` row) to `U`. Registering a purge-only lifetime guard (`beginEmbedUsagePurgeGuard`) BEFORE re-validating live non-private `og_objects` membership (`livePublicCaptureIDs`) and passing that guard as `parentInFlight` into `embedInputsBetweenWith` closes the pre-registration preparation gap across every interleaving while preserving single-call mixed-owner batching.

## Operational scope & known residuals

- **Process scope of in-flight/async purge coordination:** `PurgeEmbeddingUsageOwner`'s in-flight call tracker (`usageInFlight`) and async writer flush (`FlushEmbeddingUsage`) coordinate concurrent embedder calls and queued writes within the single `corpusd` host process serving the `graph` database (consistent with Choir's single-`corpusd` custody model). If multiple independent `corpusd` processes ever wrote to the same `graph` DB concurrently, cross-process purge coordination would be required.
- **Bounded shutdown residual on hung DB driver:** `closeEmbeddingUsageWriter` waits up to `embeddingUsageCloseTimeout` (2s) for graceful drain and then up to `embeddingUsageCancelGrace` (500ms) after cancelling `baseCtx` before accounting remaining unstarted queued items in `EmbeddingUsageDropped` and returning so `Store.Close()` never hangs unboundedly. If a single in-progress DB driver call ignores context cancellation past `embeddingUsageCancelGrace`, that one in-flight call remains detached until `Store.Close()` closes the underlying SQL pool (which interrupts it and increments `EmbeddingUsageWriteErrors`), rather than blocking shutdown forever.
- **Restart / crash boundary:** `CaptureReadinessWriteErrors`, `EmbeddingUsageWriteErrors`, and `EmbeddingUsageDropped` are process-local counters that reset across restarts, and a hard crash mid-embedder-call loses that in-flight usage row (no pre-call pending WAL row).

## Belief and remaining error

Belief: Implementing `capture_readiness`, `embedding_usage_records`, and detachable `embedding_usage_scopes` in `corpusd` (`internal/platform`) plus non-duplicating usage extraction in `internal/embedder` closes `GAP-N0-1` and `GAP-N0-4` cleanly while preserving original single-call dispatch batching, custody, privacy, authorization, and exact replay semantics.

Remaining error: Local disposable PostgreSQL/pgvector tests prove producer correctness and schema behavior only. Remaining K27 N0 gaps (`GAP-N0-2`, `GAP-N0-3`, `GAP-N0-5`, `GAP-N0-6`, `GAP-N0-7`), two-seat review, staging deploy, and live Paper observation remain open until separate review and landing.

### Export bounds after repeated reads

The wall clock decides whether a window is closed. A monotone clock orders
calls and exports within the process. Neither clock can widen the requested
interval. At a frozen instant, read twice, write once, then request an end
exactly two microseconds after that instant. The row at the excluded endpoint
must stay out even when the result carries an incomplete coverage warning.
Check the page and watermark against PostgreSQL before changing the shared
snapshot calculation. Cross-process clocks remain outside this proof.

CI 52625655006 flagged the unbounded embedder release in the purge
fixture. A failed purge could strand the worker. Bound both the worker
and its completion wait using one cancellable test deadline.

### December 30 — a write timestamp can precede visibility

At 24c7023f25 the vector worker samples ready_at in a savepoint before
committing the surrounding transaction. In TestCaptureReadinessVisibilityBoundary
a second PostgreSQL reader queried the window ending at 10:00 while a
09:59:59 readiness write was open. It saw zero rows. After the writer
committed at the simulated time 10:00:01, the identical window returned
one row. The disposable test exercised the readiness savepoint directly.
It did not measure actual Paper transaction durations.

A replay using ready_at alone could expose a capture to an earlier edition.
Keep the observation for diagnostics. Require separate evidence of committed
visibility for replay, including when an edition falls between the write and
commit. Refuse missing evidence after a crash and preserve the first proof
on re-embedding. No clock reconstructed from mutable object metadata can
close this gap. A bound observed after commit can exclude some material that
was already visible. It cannot establish the exact commit instant.

The original page query joined all web captures and observations before
filtering on a coalesced identity. A targeted lookup should be able to
seek the requested keys in each source. Limit the observed and historic
keys separately, omit the historic arm for time-bounded queries, then
fetch metadata and vector presence only for the merged page. Keep the
current-object privacy and scope checks before emitting each result.

A missing embedding_usage_scopes table returned a complete owner export
with no shared attempts. The missing-table test reproduced this with a
renamed table. Repeating an idle export at a frozen host clock also moved
the returned boundary by one microsecond per read. Requesting that same
boundary then reported an unclosed window. Tests must retain new attempts
registered at the previous boundary, including co-batched work and retries.
The in-memory watermark and loss counters still do not attest continuity
through process restart.

## Boundary assessment after integrated review

Visibility before commit, disappearing captures after scope changes and
missing usage scopes share a failure mode. A current object ID cannot
stand in for an observation made in one scope at one time. A moved
capture should appear as missing evidence in its current scope. Never
copy its former owner's clocks or readiness into that scope. A failed
savepoint can leave a stale row, so enforce this on reads as well.
Check old, new, global and time-window views, including stale rows.

Separately, limiting returned IDs does not limit the work to find them.
The first page test used a single explicit ID with sequential scans
disabled. Check populated, analyzed PostgreSQL plans with a cursor and
no IDs for both historical and observed arms. Selective time windows,
private rows and sparse historic gaps can still require scanning many
keys. Completeness across producer restarts needs independent evidence.

## Reframe the producer boundary after integrated re-review

Scope must survive both sides of the external embedding call. A computer
change can pass both ID and owner checks while invalidating the prepared
embedding. Check the complete tuple before dispatch and under the write
lock. A missed post-commit observation must remain explicitly missing.
Sampling with the same host clock as edition selection after commit avoids
a second clock domain. A later observation cannot recover first visibility.

The async usage writer has no durable record of unfinished calls or
drops after a crash. A zero loss counter only describes this Store.
Refuse complete coverage on exports without a lower bound or starting
before the writer instance. This conservative choice sacrifices
multi-boot completeness until a durable continuity proof exists. It
assumes one corpusd writer and a monotone host clock.

## Export interval validity

The coverage predicate checked a requested end against the host clock
but only compared the start against process startup. A future start or
an inverted range could certify an empty result. Treat the effective
half-open interval as one contract for direct reads, JSON, bounded
NDJSON headers and streaming trailers. A nonempty interval within the
writer's lifetime still cannot prove continuity across a deployment
overlap. Name the coverage scope in every format. Require independent
writer exclusivity evidence before any live freeze.

### Explicit bounds and omitted bounds

Review identified a second representation for an absent end. An explicit
RFC3339 year-one UTC instant decodes to the same zero value used for omitted
Go bounds. An inverted HTTP request could therefore certify a different
interval. Reject explicit zero, blank and repeated bounds before conversion
to the internal query. Test both bounds across all formats, future pairs
and the writer boundary. A rounded-empty interval cannot prove coverage.
