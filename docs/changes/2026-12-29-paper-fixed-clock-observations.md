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
edition snapshots establish one consistent read-only `REPEATABLE READ`
PostgreSQL transaction over Store B (`og_objects`/`og_edges`) first (pinned via
`SELECT 1 FROM og_objects LIMIT 1` and bracketed by `[snapBefore, snapAfter]`,
after any guest HTTP, backlog fsync, previous-ledger read, and DB pool wait) and
use that actual acquisition clock (`editionSampleClock = snapAfter`) consistently
for drift gating, data/event bounds, score overlay, `record.SampleClock`,
`edition.SampleClock`, `slot_drift_ms`, and scheduler `lastSampleClock`,
distinct from backlog and request clocks. Planned `slot_clock`, `sample_clock`,
and `window_start` preserve full `RFC3339Nano` fractional precision through
ledger serialization, chronological sorting, lookup, and consecutive interval
handoffs (`exact_as_of_slot` is true only when `snapBefore == slot_clock &&
snapAfter == slot_clock`; drifted scheduled live slots record
`clock_note="live_snapshot_at_sample_clock"` and `exact_as_of_slot=false`, and
drift >60s fails closed as `slot_drift_exceeds_live_window`). Snapshot queries
with caller-supplied `?at=` are strictly verified-ledger lookups (400 future,
200 verified observed hit, 503 exact recorded unavailable hit preserving
original digest and reason, 500 on ledger read error, 409 unavailable on
ledger miss — never inferring an exact historical slot from a caller-supplied
clock); live current snapshots use omitted `?at` (`ObservePaperEditionNow`,
succeeding 200 on real advancing clocks). Pool selection,
`front_updated_at` (including production `pub.UpdatedAt` fallback when both
`front_updated_at` and version `published_at` are missing/invalid), `title`, and
`route_bare` match `ListFrontStories` + `frontRowOf` + `frontrank.RankScored`
parity on live snapshots (while future-dated versions under clock skew are
deliberately excluded to prevent future leakage); interval availability events
are selected inside the same transaction via `idx_paper_event_clock_v3` without
an `updated_at ±1s` prefilter (handling `updated_at`/`published_at` skew),
preserve immutable public Autopaper versions whose parent was later merged
(`publication_state="merged"`), and fail closed as `unavailable` when parent
eligibility cannot be established (`tombstone=TRUE` or unestablished state), on
corrupt metadata, missing manifests, or scan-cap overflow instead of silently
marking intervals quiet. Backlog samples read Paper guest obligations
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

### December 29 interval isolation

Use a partial expression index on publication time and owner. A background
build runs independently at retrieval startup and retries on periodic ticks. Keep
the exact nanosecond fraction separate from PostgreSQL's microsecond
timestamp conversion. The cap applies after interval selection. Tombstoned
versions in the window withhold an observation. A malformed or absent
publication clock falls back to creation time for selection, so damage
with an unknowable original clock can only be attributed to that fallback
window. An old damaged version may still prevent reading its own parent
when the current front requires that history.

An explicit snapshot lookup reports ledger anomalies as errors. A live
snapshot identifies an omitted backlog as unrequested and a missed exact
cutoff discards a delayed guest sample. The score file remains outside the
database snapshot. The index adds host storage and its build and steady
state cost have not been measured on Paper.

Rollback the reader and retrieval migration first. Once all dependent
processes have stopped, remove the derived index idx_paper_event_clock_v3
before the function paper_publication_epoch_v3(text,timestamptz).

Proof on the local PostgreSQL fixture. Before correction an empty hour
returned scan overflow. A damaged ledger slot returned HTTP 409. Afterward
the uncached race run matching TestPaperObservation, TestHostPaperObligations
and TestEdgesIndex passed, including 50,001 older damaged rows, the index
plan with sequential scans disabled, nanosecond cutoffs and HTTP 500 on
damage. This does not establish production planner choice or throughput.

### December 29 review corrections

The first interval candidate still waited for index construction during
migration. Its timestamp parser missed accepted noncanonical input, and
the production scheduler embedded a late backlog on a missed edition.
All three failures reproduced locally. The replacement builds at most one
event index per store at a time, independently of the edge index. A missed
slot retains its separate backlog record only. The second clock function
handles duplicate and mixed-case keys, Unicode whitespace, offset arithmetic
and nanosecond fractions. Keep the v2 name separate from any prior test
index. The focused PostgreSQL tests passed, including an asynchronous build
over 50,001 older rows. Before a usable index exists a scan can be slow.

Historical lookup refuses a damaged day when a line cannot be attributed
to a slot. For decodable records the digest check applies to the requested
window. A damaged file may therefore withhold other slots until repair.
No production measurements or deployment are claimed.

The v3 projection supersedes v2. It reads only string clock fields and
substitutes non-clock characters in a temporary lookup copy for JSON
escapes that PostgreSQL cannot decode. Original object bytes stay intact.
On restart the scheduler now returns an error on unreadable or anomalous
predecessor history, leaving the missed cutoff visible. Three SQL clock
mismatches and a torn predecessor reproduced before the change and the
focused PostgreSQL tests passed afterward. Orange, revert before activation.

The wider fixture now verifies a healthy restart before injecting ledger
damage. A separate test requires refusal after damage. The observer,
guest reader and edge-index race selection and platform and corpusd vet
passed locally. No live result is inferred.
