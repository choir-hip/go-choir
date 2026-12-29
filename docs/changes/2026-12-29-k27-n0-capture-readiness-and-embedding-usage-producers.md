---
date: 2026-12-29
title: K27 N0 capture arrival/readiness and embedding usage producers in corpusd
class: red
---
What: Added two host-authoritative K27 N0 producer tables and host-internal read routes in corpusd (`internal/platform`) plus single-call usage extraction in `internal/embedder`, closing `GAP-N0-1` and `GAP-N0-4` without touching `internal/newsroomfreeze` or `cmd/choir-k27-freeze`. `capture_readiness` records host-observed `ingested_at` on newly inserted `choir.web_capture` objects, immutable first-eligibility `ready_at` (`vector_stored`, `vector_refused`, or `owner_excluded`) with provenance and sanitized refusal class, `redelivery_count`, and an `owner_private` flag with zero raw private material; historic captures predating the seam keep `NULL` timestamps and explicit `missing` observation status rather than fabricating readiness from `embedded_on` or `fetched_at`. `ReadyCapture` surfaces additive `ingested_at`/`ready_at`/`ready_reason` when observed, and `GET /internal/platform/vectors/capture-readiness` serves host-internal public-by-default readiness pages. `embedding_usage_records` records one durable row per corpusd embedder call across bulk worker paths, import sampling, search/ask queries, and image corpus embedding — capturing `batch_id`, retry `attempt`, `item_count`, `input_bytes`, `input_runes`, server-reported tokens via `embedder.UsageEmbedder` (or explicit `token_count_status=missing`), `latency_ms`, and normalized `error_class` with zero raw text, served host-internally at `GET /internal/platform/vectors/embedding-usage`. Both tables are included in `PurgeAccountData` and `unprovedpurge.PlatformKeys`.

Why: Freezing a real seven-day K27 N0 holdout window without future leakage or uncounted work requires host-observed capture arrival vs first-eligibility timestamps (`GAP-N0-1`) and durable per-call embedding usage, retry, latency, and failure accounting (`GAP-N0-4`).

Proof: Local uncached Go test suites across `internal/embedder`, `internal/objectgraph`, `internal/sourcegraph`, `internal/platform`, and `internal/unprovedpurge` against disposable PostgreSQL 17 + pgvector fixtures plus repo gates (not proved on staging or live Paper; awaits two-seat review and landing).

Replaced: Text-only `embed_gap` journal lines and day-granularity `vec_captures.embedded_on` as the only corpusd visibility into capture readiness and embedding work.

Undo: Revert this commit and drop `capture_readiness` and `embedding_usage_records` in the `graph` database; existing object graph, vector tables, and guest tapes are unaffected.
