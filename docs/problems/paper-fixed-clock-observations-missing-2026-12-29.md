# Paper lacks reproducible fixed-clock publication and backlog observations (GAP-N0-6)

Status: open. Problem record written first before implementing K27 N0 GAP-N0-6.

## Problem

K27 N0 requires freezing a consecutive seven-day baseline window with original
edition cutoffs, canonical front placements, original revision identities,
material-update timings, and per-day queue depth and queue-age series without
future leakage, page-view dependence, or silent gap dropping
(`git show 39704e2c38:internal/newsroomfreeze/gaps.go`, `GAP-N0-6`).

Today on `main` (`4c813631ee`), the existing observation surfaces cannot
supply this series reliably:

1. **Page-view dependence and lossy capture in `choir.page_render_record`:**
   `internal/platform/front_render_record.go:16-43, 163-239` records
   `choir.page_render_record` only when an external caller hits an uncached
   `GET /internal/platform/publications/front?limit=60`, hands writes to a
   best-effort 16-slot in-memory channel that drops under pressure, and
   deduplicates by page hash (`if f.last == hash`). Quiet intervals cannot be
   distinguished from zero traffic, cache hits, or dropped writes.
2. **Missing original revision identities and material-update timings:**
   `types.DecisionShown` (`internal/types/decision_record.go:88-102`) records
   `publication_id`, `version_count`, and `updated_at`, but omits
   `publication_version_id`, `latest_revision`, `source_doc_id`,
   `source_revision_id`, `manifest_hash`, `first_published_at`,
   `latest_published_at`, `last_material_updated_at`, and `minor_update`.
   Meanwhile `internal/frontimportance` overwrites
   `/var/lib/go-choir/front-importance/scores.json` in place every 10 minutes,
   so past prominence/section inputs at an earlier cutoff cannot be rebuilt
   after overwrite.
3. **No fixed-clock reconstruction guard against future leakage:**
   `ListFrontStories` (`internal/platform/publication_front.go`) reads live
   `choir.publication` metadata (`updated_at`, `state`, latest `has_version`
   edge) and live `scores.json` at `time.Now()`, so reading a store after
   later versions, merges, or score updates leaks future state into earlier
   cutoffs.
4. **No durable periodic backlog or queue-age time series:**
   The Paper computer already exposes read-only obligation state on
   `GET /api/runtime/obligations` (`internal/agentcore/obligations_surface.go`,
   backed by `actor.SQLiteLog.UnprocessedSummary`, unprojected wakes, pending
   runs, and open work items), and `vmctl` already exposes non-waking lookup
   (`GET /internal/vmctl/lookup?computer_id=...`), but nothing on the host
   samples it on a fixed UTC clock or persists per-UTC-day backlog and queue-age
   observations.

## Existing authorities checked

- **Canonical publications and versions:** `corpusd` Store B (`og_objects`
  `choir.publication`, `choir.publication_version`, `choir.artifact_manifest`).
  Every `choir.publication_version` is written once and carries `revision`,
  `publication_version_id`, `source_doc_id`, `source_revision_id`,
  `manifest_hash`, `published_at`, and `minor_update` (Wave 4A,
  `internal/platform/publication_minor_update.go`). No parallel canonical store
  is introduced.
- **Canonical front ranking:** `internal/frontrank.RankScored` (pure, clock-free
  ranker) over `frontImportanceCache` (`scores.json`). No UI or ranking change.
- **Guest obligations:** `GET /api/runtime/obligations` read from the host
  only when `vmctl` reports `state == "active"` and a non-empty
  `computer_url`. Stopped or hibernated computers are never woken and no model
  calls are made (note: `vmctl` lookup is non-waking rather than strictly
  side-effect-free because `HandleLookup` still runs its standard active-VM
  readiness and gateway-credential reconciliation).
- **Host per-UTC-day JSONL audit precedent:** `internal/platform/artifact_gc_log.go`
  writes append-only UTC-day `.jsonl` logs under `CORPUSD_ARTIFACTS_ROOT`
  (already in `corpusd`'s `ReadWritePaths` and excluded from `artifact-gc`
  active deletion namespaces).

## Remaining evidence gaps (not fabricated)

- **Guest-side actor sample cap:** `actor.SQLiteLog.UnprocessedSummary` returns
  at most 20 oldest unprocessed samples ordered by `created_at` across both due
  and deferred updates. If more than 20 older deferred updates (such as
  scheduled `source_poll_due` wakes) precede the oldest due update while
  `actors.due > 0`, exact `oldest_due_actor_wait_ms` cannot be derived from the
  existing guest surface without a separate guest-security-surface change to
  `internal/actor/` and `internal/agentcore/`. The host observer must preserve
  this as an explicit partial/missing wait (`queue_wait_ms: null`,
  `queue_wait_exact: false`) rather than fabricating `0` or using a deferred
  update's `created_at`.
- **In-memory capture-router retry queue:** `captureRouterRetry` in
  `internal/agentcore/capture_router.go` is not exposed on
  `/api/runtime/obligations`. Exposing it requires a separate reviewed guest
  change (`nix/guest-security-surfaces.txt`).
- **Unversioned live `choir.publication` metadata (`state`, `tombstone`,
  `route_path`, `publish_mode`, `owner_id`) and overwritten `scores.json`:**
  `og_objects` does not store `tombstoned_at`, and `choir.publication` mutates
  `state`, `route_path`, `publish_mode`, and `owner_id` in place while
  `scores.json` overwrites every 10 minutes. Live fixed-clock captures read
  title/route from immutable `choir.publication_version` and `choir.artifact_manifest`
  within the live window (`<= 60s`), fail closed on non-`published` rows and
  incomplete scan caps (`edition.status = "unavailable"`), refuse future clocks,
  and return explicit `unavailable` (HTTP 409) for unrecorded historical
  snapshot queries instead of reconstructing unversioned history.
- **Deployed live seven-day series:** Local tests prove contract, determinism,
  stored-digest verification, no future leakage, quiet-interval/missing/unavailable
  preservation, and host routes, not seven live days on staging (`choir.news`).

## Structural assessment (2026-12-29, post-`c367a5941a`)

Two rounds of incremental patches (`e410e614ad6d`, `c367a5941a`) did not
converge because five defects shared a structural root:

1. **Conflated clock model and non-atomic reads:** `c367a5941a` executed
   multiple auto-commit Store B queries (`paperPublicationBatchAt`,
   `publishedVersions`, `og.GetObject`, `frontManifest`,
   `collectPaperAvailabilityEvents`) that could tear across concurrent writes,
   and treated any timestamp within 60 seconds of `now` as an exact
   retroactive `as-of slot_clock` snapshot even though mutable
   `choir.publication` fields (`state`, `tombstone`, `merged_*`/unmerge,
   `route_path`, `publish_mode`, `owner_id`, `front_updated_at`) mutate in
   place without history within seconds. Furthermore, `/snapshot?at=...`
   bypassed the verified ledger for timestamps within 60 seconds, allowing a
   post-slot merge, unmerge, or tombstone to leak into a queried slot.
   - **Structural fix:** Execute every live Store B observation inside a single
     read-only `REPEATABLE READ` PostgreSQL transaction (`paperObsTxReader`),
     explicitly separate planned `slot_clock` from honest actual `sample_clock`
     (`exact_as_of_slot` true only when `sample_clock == slot_clock`), check
     the verified durable ledger **first** for any `?at=` query regardless of
     age, and fail closed (`edition.status = "unavailable"`, HTTP `409`) for
     any unrecorded `at < now`.
2. **Dishonest backlog sample clock:** `c367a5941a` stamped planned
   `slot_clock` into `backlog.observed_at` and used `slot_clock` as the
   fallback age reference instead of the actual `sample_clock`.
   - **Structural fix:** Always pass the honest `sample_clock` when reading and
     deriving backlog observations, keeping `slot_clock` (planned UTC grid)
     distinct from `sample_clock` (actual sample time) and `recorded_at`.
3. **Silent error/corruption skipping in interval event collection:**
   `collectPaperAvailabilityEvents` `continue`d past corrupt JSON, missing
   publications/versions/manifests, and DB read errors, which could emit
   `edition.status = "observed"` with `quiet_interval: true` when real events
   were unreadable.
   - **Structural fix:** Run interval event collection inside the same
     read-only transaction, propagate DB read errors, fail closed as
     `edition.status = "unavailable"` on corrupt or broken interval records,
     and permit `quiet_interval: true` only after a clean, complete scan.
4. **Partial/capped guest obligation counts leaked as exact:** `c367a5941a`
   left `actor_due`, `actor_deferred`, and `actor_oldest_due_wait_ms` non-nil
   when `actors.truncated == true` with `due > 0`, kept `actor_oldest_due_wait_ms`
   and `queue_wait_ms` non-nil when `actors.samples` was truncated below
   `due + deferred` (samples are ordered by `created_at`, not effective due
   time `max(created_at, not_before)`), and did not withhold exactness when
   `runs` or `open_work_items` reached the guest `obligationsScanCap` (1000 in
   `internal/agentcore/obligations_surface.go:18, 267, 285`).
   - **Structural fix:** Null all truncated actor counts and due waits
     regardless of `due == 0` vs `due > 0`; null `actor_oldest_due_wait_ms`
     and `queue_wait_ms` when `len(samples) < due + deferred`; withhold
     exactness and null counts/ages when `sum(runs) >= 1000` (`runs_truncated`)
     or `open_work_items >= 1000` (`open_work_items_truncated`).
5. **Selector and wire contract parity:** Align live snapshot candidate
   selection, `front_updated_at`, `title`, and `route_bare` directly with
   `publication_front.go:ListFrontStories` + `frontRow` +
   `front_render_record.go:frontRowOf` + `frontrank.RankScored`, and verify
   both selector parity and guest obligations wire/auth parity directly in
   tests (without touching guest security surfaces).

## Failure assessment (2026-12-29, post-`98acbe2d62`)

Review of `98acbe2d62` identified four concrete snapshot-timing and
fractional-precision defects:

1. **Pre-delay edition timestamping in `RunSlot`:** `RunSlot` captured a single
   `sampleClock := p.svc.paperObsNow()` at entry and reused it for the edition
   cutoff AFTER guest HTTP (`readPaperBacklog`), backlog ledger fsync, previous
   ledger read, DB pool wait, and the first `REPEATABLE READ` statement. A
   blocked guest call or DB pool stall could cross the 60s drift threshold or
   allow mutable `choir.publication` changes while blocked, yet the edition
   still carried the pre-delay `sampleClock` (evading `slot_drift_exceeds_live_window`
   and even claiming `exact_as_of_slot = true` on post-delay state).
   - **Fix:** Separate backlog sample acquisition clock (measured around the
     guest read) from edition snapshot acquisition clock. Inside the edition
     path, open the `REPEATABLE READ READ ONLY` transaction and execute the
     first table query (`SELECT 1 FROM og_objects LIMIT 1`) to pin PostgreSQL's
     MVCC snapshot BEFORE reading `snapAfter`, bracketing `[snapBefore, snapAfter]`
     and using `editionSampleClock = snapAfter` consistently for drift gating,
     publication/version filtering, `(windowStart, editionSampleClock]` event
     bounds, score overlay, `record.SampleClock`, `edition.SampleClock`,
     `slot_drift_ms`, and the scheduler's `lastSampleClock`.
2. **Caller-supplied clock inference:** Passing `sampleClock` from callers or
   allowing `GET /snapshot?at=<T>` to fall through to live Store B on a ledger
   miss when `T == requestClock` inferred an exact historical slot from a
   caller-supplied timestamp rather than actual snapshot acquisition.
   - **Fix:** Remove caller-supplied `sampleClock` parameters; make
     `GET /snapshot?at=<T>` strictly ledger-only on `?at=` (400 future, 200
     verified ledger hit, 409 unavailable on ledger miss), reserve live MVCC
     snapshot capture for omitted `?at` (`ObservePaperEditionNow`), and in
     `ObservePaperEditionCutoff` require the actual acquisition bracket
     `[snapBefore, snapAfter]` to satisfy `snapBefore == slotClock && snapAfter == slotClock`
     (otherwise fail closed `unavailable`).
3. **Fractional-second truncation on `WindowStart`, `SlotClock`, and ledger lookup:**
   Formatting `WindowStart`, `SlotClock`, `paperObservationID`, and `/snapshot`
   lookup keys with `time.RFC3339` dropped subsecond precision from prior
   `editionSampleClock` handoffs (causing duplicate or dropped events across
   subsecond boundaries) and could mis-match fractional `?at=` queries.
   - **Fix:** Format `WindowStart`, `SlotClock`, `paperObservationID`, and
     query bounds with `time.RFC3339Nano` (identical to `RFC3339` on whole
     seconds, lossless on fractional seconds), compare parsed `time.Time` on
     ledger lookup, and sort ledger records and availability events by parsed
     `time.Time` rather than ASCII `RFC3339Nano` order (where `'.' < 'Z'`).
4. **Live omitted-`?at` double-read, recorded-unavailable/error masking,
   interval merged/tombstoned & `updated_at` skew, and `FrontUpdatedAt` fallback:**
   - **Live omitted-`?at`:** `98acbe2d62` read `time.Now()` twice and required
     equality, causing `503` on real advancing clocks. Fix: `ObservePaperEditionNow`
     acquires the MVCC snapshot once and returns `200 OK` on real advancing clocks.
   - **Recorded unavailable & ledger errors:** `/snapshot?at=` previously ignored
     recorded `unavailable` ledger entries (overwriting them with a fresh `409`
     digest/reason) and swallowed `ReadPaperObservations` errors. Fix: propagate
     ledger read errors (`500`) and return recorded `unavailable` entries verbatim
     (`503`) preserving exact `content_sha256` and `unavailable_reason`.
   - **Interval eligibility & `updated_at` skew:** `collectPaperAvailabilityEventsTx`
     previously used an `updated_at ±1s` SQL prefilter (missing rows whose
     `updated_at` skewed >1s from `metadata.published_at`) and silently skipped
     merged/tombstoned parents (which could erase real interval publications and
     falsely report `quiet_interval: true`). Fix: scan owner-scoped
     `choir.publication_version` via `idx_og_objects_kind_owner` without an
     `updated_at` prefilter (failing closed if `eventsScanCap` is exceeded),
     preserve immutable public Autopaper interval events when `state == "merged"`
     (with `publication_state: "merged"`), and fail closed as `unavailable` when
     parent eligibility cannot be established (`tombstone = TRUE` or non-`published`
     / non-`merged` state).
   - **`FrontUpdatedAt` fallback & future-exclusion parity:** Match
     `publication_front.go:672-677` exactly (`meta.FrontUpdatedAt` ->
     `latest.meta.PublishedAt` -> `pub.UpdatedAt`, never `vObj.CreatedAt`) when
     `!futureVersionExcluded`; document that `futureVersionExcluded == true`
     intentionally diverges from live `ListFrontStories` to uphold no-future-leakage.

## Belief and rollback

Belief: adding a host-owned, read-only fixed-clock Paper observation producer
and per-UTC-day JSONL ledger in `corpusd` closes the host producer side of
GAP-N0-6 without touching guest security surfaces, model calls, ranking, or
parallel canonical state.

Rollback: revert the commit; remove `<artifactsRoot>/paper-observations/` if
desired (derived observational JSONL only, zero effect on canonical
publications, rankings, or guest state).

### Interval isolation, December 29

The cap in fe12ed1247 counts all owner history. That makes a quiet hour
unavailable once the archive grows and lets unrelated damaged records
invalidate subsequent windows. The prior updated_at range omitted real
events under clock skew. Treat publication time as an indexed projection,
using created_at to locate unreadable and undated rows. Keep metadata
validation and the interval in the same snapshot. An in-window tombstone
cannot prove quiet. Test archive overflow separately from interval overflow,
sub-microsecond boundaries, clock skew, corruption and tombstones. The
projection must be rebuildable without changing publication rows.

### Structural assessment after interval review

Three clocks must remain independent. Index maintenance cannot gate the
retrieval loop. A sample after the live window belongs to the backlog
ledger only. An index that can disagree with the reader at selection time
cannot justify a quiet interval. Exercise actual RunSlot, migration without
the index, a populated asynchronous build and differential SQL/Go cases
including offsets, mixed-case keys, duplicates and Unicode whitespace.
Keep the live front selector and publication writers unchanged.

### Clock projection and restart integrity

A producer can lose an event at either end of the interval. PostgreSQL
materializes unrelated JSON strings while locating published_at and can
reject escapes Go accepts. On restart a failed or anomalous ledger read
can look like an absent prior observation. Test both before changing the
index and scheduler. The fixed slot passed to buildPaperEditionOnTx is
needed for the exactness comparison. That function derives the selector
and event clock from snapAfter, independent of the scheduled slot.
