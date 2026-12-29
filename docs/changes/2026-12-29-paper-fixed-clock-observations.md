---
date: 2026-12-29
title: Add fixed-clock Paper publication and backlog observations for K27 N0 GAP-N0-6
class: orange
---
What: Added a host-side fixed-clock Paper observation producer, per-UTC-day
append-only JSONL ledger (`<artifactsRoot>/paper-observations/YYYY-MM-DD.jsonl`),
UTC scheduler (5-minute backlog samples and hourly canonical edition cutoffs),
and host-internal read-only endpoints (`GET /internal/platform/paper-observations`
and `GET /internal/platform/paper-observations/snapshot`) in `corpusd`. Each
observation reads existing Store B publications and immutable versions strictly
as of the fixed `slot_clock` (no future leakage on versions, titles, merges, or
`scores.json`), preserves original revision identities and material-vs-minor
update timings, preserves quiet intervals explicitly, and reads Paper guest
obligations (`GET /api/runtime/obligations`) through `vmctl`'s non-waking lookup
only when active without fabricating missing values.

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
