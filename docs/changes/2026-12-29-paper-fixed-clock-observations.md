---
date: 2026-12-29
title: Add fixed-clock Paper publication and backlog observations for K27 N0 GAP-N0-6
class: orange
---
What: Added a host-side fixed-clock Paper observation producer, per-UTC-day
append-only JSONL ledger (`<artifactsRoot>/paper-observations/YYYY-MM-DD.jsonl`,
schema `choir.paper-observation.v1` / query schema
`choir.paper-observation-window.v1`, mode `0700`/`0600`, file and
parent-directory fsync, `RWMutex`-serialized reads/writes, and write- and
read-time `content_sha256` digest verification), UTC scheduler (5-minute
backlog samples and hourly canonical edition cutoffs), and host-internal
read-only endpoints (`GET /internal/platform/paper-observations` and
`GET /internal/platform/paper-observations/snapshot`) in `corpusd`. Live
edition snapshots run inside one consistent read-only `REPEATABLE READ`
PostgreSQL transaction over Store B (`og_objects`/`og_edges`) and explicitly
separate planned `slot_clock` from honest actual `sample_clock`
(`exact_as_of_slot` is true only when `sample_clock == slot_clock`; drifted
scheduled live slots record `clock_note="live_snapshot_at_sample_clock"` and
`exact_as_of_slot=false`, and drift >60s fails closed as
`slot_drift_exceeds_live_window`). Snapshot queries with `?at=` always check
the verified ledger first regardless of age, refuse future clocks (400), and
fail closed with explicit `edition.status="unavailable"` (409) for any
unrecorded `at < now` instead of reconstructing unversioned mutable
`choir.publication` history (merges, unmerges, tombstones). Pool selection,
`front_updated_at`, `title`, and `route_bare` match `ListFrontStories` +
`frontRowOf` + `frontrank.RankScored` parity while preserving
`last_material_updated_at` and original revision identities; interval
availability events are read inside the same transaction directly from
immutable `choir.publication_version` rows before top-60 truncation and fail
closed on corrupt metadata, missing manifests, or scan-cap overflow instead of
silently marking intervals quiet. Backlog samples read Paper guest obligations
(`GET /api/runtime/obligations`) at honest `sample_clock` through `vmctl`'s
non-waking lookup only when active (zero model calls, never wakes stopped VMs;
`vmctl` lookup still performs standard active-VM readiness/credential
reconciliation), nulling failed, omitted, or truncated subsections (`actors`
including `due > 0`, sample-capped due waits, and guest `obligationsScanCap`
1000 on `runs` and `open_work_items`) and aggregate `queue_depth`/`queue_wait_ms`
instead of fabricating zero or leaking lower bounds as exact counts.

Why: Close the host producer side of K27 N0 GAP-N0-6 so canonical edition
cutoffs, original revision identities, material-update timings, and periodic
backlog/queue-age series are captured durably and reproducibly independently of
page views, with zero model calls, zero UI/ranking changes, and no parallel
canonical store.

Proof: Local uncached race tests in `internal/platform` and `cmd/corpusd` plus
local repo gates (pending independent seat review, CI, and staging deploy).
Not proved live on staging for seven consecutive days. Remaining guest-side
evidence gaps (20-sample cap on `actor.SQLiteLog.UnprocessedSummary` masking
due wait behind >20 older deferred updates, and in-memory capture-router retry
queue not yet exposed on `/api/runtime/obligations`) are preserved explicitly as
partial/missing observations and documented in
[paper-fixed-clock-observations-missing-2026-12-29.md](../problems/paper-fixed-clock-observations-missing-2026-12-29.md).

Replaced: Relying solely on page-view-triggered, best-effort, deduplicated
`choir.page_render_record` writes for K27 N0 baseline reconstruction (the
existing page-render record and front ranking remain unchanged).

Undo: Revert this commit; optionally remove
`<artifactsRoot>/paper-observations/` (derived observational logs only; zero
effect on canonical publications, rankings, or guest state).
