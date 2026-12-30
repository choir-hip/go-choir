# K27 fixed-clock Paper observations: predecessor-ledger failure recording, HTTP anomaly alignment, append newline isolation, overlay mtime leakage, and corrupt published_at fallback (2026-12-30)

Status: mitigated locally (pending review, CI, and staging deploy). Problem and structural assessment recorded before code changes, extending [paper-fixed-clock-observations-missing-2026-12-29.md](paper-fixed-clock-observations-missing-2026-12-29.md).

## Problem

Review of `ecddc15878` (`internal/platform/paper_observations*.go` and `internal/platform/publication_front_importance.go`) identified five boundary-integrity defects in the K27 fixed-clock observation producer:

1. **Corrupt or unreadable predecessor ledger leaves no explicit unavailable cutoff on disk (`paper_observations_schedule.go:148-155`):**
   When `PaperObservationScheduler.RunSlot` restarts (or has an empty in-memory predecessor) and `ReadPaperObservations` returns an error or non-empty `Anomalies`, `RunSlot` refuses to emit an observed edition and returns an error, but writes no `edition_cutoff` record at all. On disk, an explicitly refused edition cutoff is indistinguishable from silent scheduler downtime (`unavailable_edition_slots == 0` instead of `1`, and no durable `unavailable_reason` survives for cross-day cutoffs or post-repair audit).
2. **HTTP anomaly handling diverges between the two observation routes (`paper_observations_http.go:82-89` vs `168-177`):**
   `HandleInternalPaperObservationSnapshot` (`GET /internal/platform/paper-observations/snapshot?at=...`) fails closed with HTTP `500` (`paper observation ledger integrity failure`) when `len(qres.Anomalies) != 0`, whereas `HandleInternalPaperObservations` (`GET /internal/platform/paper-observations`) returns HTTP `200 OK` with the damaged window's partial records and an `anomalies` array. An internal consumer gating on HTTP status can accept a damaged ledger window as healthy.
3. **Malformed or unterminated ledger lines silently poison subsequent appends (`paper_observations_store.go:138-155`):**
   `RecordPaperObservation` opens `<day>.jsonl` with `O_WRONLY|O_APPEND|O_CREATE` and writes `<json>\n` without checking whether a non-empty existing file ends with `\n`. If a prior crash or torn write left `{torn` without a trailing newline, the next valid record is appended as `{torn{"schema":...}\n`, silently destroying the newly appended valid record (including an explicit `unavailable` cutoff recorded right after detecting the damaged ledger).
4. **Score overlay snapshot ignores file `ModTime` whenever `scored_at` is set (`publication_front_importance.go:304-319`):**
   `frontImportanceCache.snapshotAt(observedAt)` initializes `refTime := info.ModTime().UTC()` and then unconditionally overwrites `refTime = parsed` whenever `file.ScoredAt != ""`, discarding `info.ModTime()` completely. A later `scores.json` rewritten after `observedAt` (e.g., with a carried-forward or skewed `scored_at <= observedAt`, or changed rows/section list) leaks into an earlier snapshot instead of returning `future_excluded`. In addition, `os.Stat` followed by `os.ReadFile` reads two separate path lookups rather than statting the opened file descriptor.
5. **Invalid non-empty `published_at` silently falls back to `created_at` in `observePublicationSnapshotTx` (`paper_observations.go:1835-1840`):**
   `collectPaperAvailabilityEventsTx` distinguishes absent `published_at` (legitimate legacy fallback to `created_at`) from non-empty malformed `published_at` (fail-closed `edition_events_corrupt_version_timestamp`), whereas `observePublicationSnapshotTx` falls back to `vObj.CreatedAt.UTC()` on *any* `parsePaperTimestamp` error. A top-60 story with a corrupt non-empty `published_at` outside the current interval window can therefore emit `edition.status = "observed"` with a fabricated publication timestamp and unsound future-exclusion filtering.

## Structural assessment

All five defects share one root cause: **asymmetric fail-closed boundary enforcement across the three observation layers (JSONL ledger, filesystem score overlay, and Store B version timestamps).**

- **Ledger boundary (`paper_observations_store.go`, `paper_observations_schedule.go`, `paper_observations_http.go`):**
  Append-only JSONL durability requires line-boundary isolation on every append (never concatenating onto an unterminated prior line while never altering or deleting the corrupt line). Refusing a corrupt/unreadable predecessor in `RunSlot` must both preserve the fail-closed error return and durably record an explicit `unavailable` `edition_cutoff` (`previous_edition_ledger_corrupt` / `previous_edition_ledger_unreadable`, `backlog: nil`) after clearing cached predecessor state. Both host-internal HTTP read endpoints must apply the exact same fail-closed HTTP `500` integrity response when `len(anomalies) != 0` (preserving `error` and surfacing `anomalies` for diagnostics).
- **Score overlay boundary (`publication_front_importance.go`):**
  `snapshotAt(observedAt)` must open the file once, read its bytes, inspect the opened descriptor's `ModTime` (before and after reading, taking the later timestamp), and reject as `future_excluded` whenever *either* `modTime > observedAt` or `scored_at > observedAt`. Staleness checks `observedAt.Sub(refTime) > frontImportanceMaxAge || observedAt.Sub(modTime) > frontImportanceMaxAge`. Legitimate historical test fixtures that simulate earlier score files must set file mtime (`os.Chtimes`) consistent with the simulated file write time rather than relying on wall-clock `time.Now()` mtime.
- **Version clock boundary (`paper_observations.go`):**
  `observePublicationSnapshotTx` must apply the exact same absent-vs-corrupt rule as `collectPaperAvailabilityEventsTx`: empty/whitespace `vMeta.PublishedAt` retains the legacy `vObj.CreatedAt.UTC()` fallback (keeping `front_updated_at` parity with `ListFrontStories`), while non-empty unparseable `vMeta.PublishedAt` fails closed with `unavailableReason = "edition_corrupt_version_timestamp"` so `buildPaperEditionOnTx` returns `edition.status = "unavailable"`.

## Scope and boundaries

- Touches only `internal/platform/paper_observations*.go`, `internal/platform/publication_front_importance.go`, their tests, and dedicated docs/claim/change files.
- Does not touch capture readiness, embedding usage, DDL/indexes, `frontImportanceCache.loadWithList` live front ranking, or gateway.
- Mutation class for the implementation change: `orange` (`rollback: revert`).

## Belief and remaining error

Belief: closing these five boundary asymmetries with tests written before code makes corrupt-predecessor handling, HTTP anomaly refusal, append isolation, overlay mtime gating, and version-timestamp validation consistent across all K27 observation paths without changing live ranking, schema, or unrelated subsystems.

Remaining error: local disposable PostgreSQL 17 tests prove the producer and HTTP contract, not live 7-day staging operation on `choir.news`.

## Ledger scope and integrity

The prospective JSONL writer serializes the configured owner list even
in backlog-only observations. Account purge preserves published links
and stories with detached authors, but has no reason to retain this
separate membership list. Preserve a deterministic scope comparison
without storing the list. A set digest still allows membership guesses
given candidate IDs. Keep it internal. Public titles and canonical links
remain publication evidence under the existing publication rule.

The content digest intentionally ignores finalization time to compare
identical samples. Drift is derived from the two sample clocks and
should be covered. Test changed drift and reordered owner sets before
integrating. This is a red change to host evidence only, reversible by
reverting before collection. Never mix differently hashed observations.
