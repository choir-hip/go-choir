# K27 N0 lacks host-recorded capture arrival/readiness timestamps and durable embedding usage records (2026-12-29)

Standing: governing | kind: happened | settled-by: corpusd persists host-observed capture arrival/first-eligibility readiness (without fabricating historic timestamps) and durable per-call embedding usage/failure/retry records across all embedder paths, verified by uncached tests, repo gates, and two-seat review.

## Red-class mutation boundary

- **Mutation class:** red
- **Protected surfaces:** tape and evidence (host-side evidence telemetry in Store B), privacy (zero raw private material in readiness and usage records; fail-closed exclusion of `owner_private` captures; account-purge cleanup), provider/embedder accounting (every corpusd embedder call, retry, refusal, and failure recorded without duplicate calls).
- **Conjecture delta:** Persisting host-observed arrival and first-eligibility readiness timestamps (`capture_readiness`) plus durable per-call embedding usage/failure/retry records (`embedding_usage_records`) in `corpusd` closes `GAP-N0-1` and `GAP-N0-4` without duplicating capture payloads, fabricating historic readiness, or adding extra embedder calls.
- **Evidence class:** uncached Go unit and PostgreSQL/pgvector integration tests on disposable fixtures, repo gates (`scripts/check-entries`, `scripts/check-doc-standing`, `scripts/check-guest-security-epoch`, `cmd/lockscope`), and two-seat code review (local only; staging/live proof awaits review and landing).
- **Heresy delta:** none. Canonical custody stays unchanged (`corpusd` remains sole writer of Store B capture/vector derived and host-observed telemetry; guest computers write no readiness or embedding usage rows; no new canonical copy of guest state).
- **Rollback:** Revert the commits and `DROP TABLE IF EXISTS capture_readiness, embedding_usage_records` in the `graph` database. Existing `og_objects`, `proj_capture_*`, `vec_*`, and guest tapes are untouched; `ReadyCapture` additions are additive `omitempty` JSON fields.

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
- **R4 (First eligibility — owner-excluded & zero private material):** Owner-private captures record `ready_reason = "owner_excluded"`, `owner_private = true`, and zero raw private material (no title, URL, body, lead, or label strings). Default public readiness reads exclude them via both `owner_private` and live `og_objects` metadata checks (fail closed if a capture later becomes private).
- **R5 (Immutability under redelivery, re-embed, transient failure, tombstone):** Redelivery increments `redelivery_count` and `last_seen_at` without changing `ingested_at` or `ready_at`. Re-embedding or re-importing never overwrites first `ready_at`. Transient embedder failures and tombstones/supersessions never fabricate `ready_at`.
- **R6 (No fabricated historic readiness; explicit missing observations):** Historic captures in `og_objects` (with or without prior `vec_captures` rows) report `ingested_status = "missing"` and `ready_status = "missing"` (`availability_status = "missing_observation"`). Re-embedding a historic capture that already had a `vec_captures` row does not fabricate `ready_at`. First-ever embedding of a historic capture records `ingested_status = "missing"` and `ready_status = "observed"`. `ReconcileCaptureIndex` never backfills `capture_readiness`.
- **R7 (ReadyCapture, authorization, purge):** `ReadyCapture` surfaces additive `ingested_at`, `ready_at`, `ready_reason` when observed and omits them when missing. `GET /internal/platform/vectors/capture-readiness` enforces `trustedInternalCaller` (403 otherwise), rejects bad params (400), excludes private rows by default, and supports deterministic pagination. Account purge removes owner rows and `unprovedpurge.PlatformKeys` includes `capture_readiness`.

### GAP-N0-4: Durable embedding usage, retry, and failure ledger

- **E1 (Single HTTP call with honest token reporting):** `embedder.Client.EmbedWithUsage` makes one HTTP POST to `/v1/embeddings`, returns server-reported `usage` (`Reported: true`) when present, and marks `Reported: false` when omitted (never fabricating tokens).
- **E2 (Full call-site coverage):** Every corpusd embedding path (worker fast/backfill captures, stories, takes, podcast transcripts, podcast clips, import sample, vector search, published ask, published search, image register/backfill/lookup) writes one durable `embedding_usage_records` row per invocation with identity (`record_id`, `batch_id`), `occurred_at`, `stage = "embedding"`, `shape`, `caller`, `embedder_unit`, `provider`, `model_hash`, `served_model`, `attempt`, `status`, `error_class`, `http_status`, `item_count`, `input_bytes`, `input_runes`, `prompt_tokens`/`total_tokens` (`NULL` when missing), `token_count_status`, and `latency_ms`.
- **E3 (Failures and retries):** Batch failure (`attempt = 1`) plus per-item isolation retries (`attempt = 2`, same `batch_id`) each emit their own durable row matching exact embedder calls. Refusals, 429, 5xx/4xx, timeouts, cancellations, decode errors, and transport errors map to normalized `status` and non-empty sanitized `error_class` with `token_count_status = "missing"`.
- **E4 (No raw private material & no failure cascade):** Raw input text, query text, and raw upstream error bodies are never stored. Ledger write failures never fail an embedding call or search; they log and increment an observable write-error counter.
- **E5 (Authorization, queryability, purge):** `GET /internal/platform/vectors/embedding-usage` enforces `trustedInternalCaller` (403 otherwise), validates filters (`since`, `until`, `limit`, `shape`, `status`, `after`), returns deterministic keyset-ordered rows, and reports missing-token counts. Account purge removes owner-scoped rows and `unprovedpurge.PlatformKeys` includes `embedding_usage_records`.

## Belief and remaining error

Belief: Implementing `capture_readiness` and `embedding_usage_records` in `corpusd` (`internal/platform`) plus non-duplicating usage extraction in `internal/embedder` closes `GAP-N0-1` and `GAP-N0-4` cleanly while preserving custody, privacy, authorization, and exact replay semantics.

Remaining error: Local disposable PostgreSQL/pgvector tests prove producer correctness and schema behavior only. Remaining K27 N0 gaps (`GAP-N0-2`, `GAP-N0-3`, `GAP-N0-5`, `GAP-N0-6`, `GAP-N0-7`), two-seat review, staging deploy, and live Paper observation remain open until separate review and landing.
