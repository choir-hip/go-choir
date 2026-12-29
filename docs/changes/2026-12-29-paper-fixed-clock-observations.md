---
date: 2026-12-29
title: Add fixed-clock Paper publication and backlog observations for K27 N0 GAP-N0-6
class: orange
---
What: Added a host-side fixed-clock Paper observation producer, per-UTC-day
append-only JSONL ledger (`<artifactsRoot>/paper-observations/YYYY-MM-DD.jsonl`,
mode `0700`/`0600`, file and parent-directory fsync, `RWMutex`-serialized
reads/writes, and write- and read-time `content_sha256` digest verification),
UTC scheduler (5-minute backlog samples and hourly canonical edition cutoffs),
and host-internal read-only endpoints (`GET /internal/platform/paper-observations`
and `GET /internal/platform/paper-observations/snapshot`) in `corpusd`. Live
fixed-clock observations anchor Store B publication scans to `slot_clock`
(owner-scoped when configured), collect interval availability events directly
from immutable `choir.publication_version` rows before top-60 truncation (so
off-top-60 minor updates and >60-story intervals are preserved), match
`ListFrontStories` legacy `front_updated_at` fallback parity while preserving
`last_material_updated_at`, filter versions strictly `<= slot_clock` (no future
leakage on versions, titles, routes, or `scores.json`), refuse future clocks,
fail closed with explicit `edition.status="unavailable"` on incomplete scans or
unrecorded historical clocks (returning verified recorded cutoffs when present
instead of reconstructing unversioned live `choir.publication` history after
merges/unmerges/tombstones), preserve original revision identities and quiet
intervals, and read Paper guest obligations (`GET /api/runtime/obligations`)
through `vmctl`'s non-waking lookup only when active (note: `vmctl` lookup
still runs standard active-VM readiness/credential reconciliation without waking
stopped VMs or calling models) while leaving failed, omitted, or truncated
subsections (`wakes`, `runs`, `open_work_items`, `actors`, including
`actors.truncated` when `due == 0`) and aggregate `queue_depth`/`queue_wait_ms`
null instead of fabricating zero.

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
