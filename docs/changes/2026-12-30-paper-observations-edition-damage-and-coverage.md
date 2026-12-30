---
date: 2026-12-30
title: Fail closed with typed unavailable cutoffs on edition damage and build errors, decouple backlog writes, partition coverage, and verify UTC day placement
class: red
---
What: Closed six K27 host-evidence integrity defects in
`internal/platform/paper_observations*.go` while preserving `2de251ec91` scope
digest (`owner_set_sha256`, no raw owner list) and drift digest binding
(`slot_drift_ms` covered by `content_sha256`):
(1) `paperObsTxReader.publishedVersions` now separates Store B data damage from
DB errors and fails closed with typed reasons (`corrupt_version_edge`,
`duplicate_version_edge`) instead of silently skipping corrupt JSON,
`revision <= 0`, empty `to_id`, or duplicate revision edges;
(2) `paperObsTxReader.frontManifest` separates manifest damage
(`missing_manifest`, `duplicate_manifest_edge`, `corrupt_manifest_edge`,
`tombstoned_manifest`, `corrupt_manifest`) from DB/storage I/O errors;
(3) `observePublicationSnapshotTx` and `collectPaperAvailabilityEventsTx` now
consistently map all Store B damage on Autopaper publications/versions/manifests
(corrupt publication metadata, published story missing `route_path` or having
zero versions, corrupt/duplicate `has_version` edges, missing/tombstoned
versions, corrupt version metadata or `published_at`, and
missing/duplicate/corrupt/tombstoned manifests) to typed `edition.status =
"unavailable"` records while keeping genuinely empty/non-eligible stores
(empty DB, owner/opinion/other-owner, merged, private, future-only) as
`edition.status = "observed"`;
(4) `PaperObservationScheduler.RunSlot` isolates backlog sampling/recording
from the hourly edition cutoff attempt (returning joined errors when backlog
fails while still attempting and persisting the edition cutoff), clears cached
predecessor state and durably persists `edition_observation_failed` (`backlog:
nil`) on non-future-clock edition build failures, and clears `backlog` on
scheduled unavailable edition cutoffs consistently;
(5) `PaperObservationCoverage` partitions `expected_edition_slots ==
observed_edition_slots + unavailable_edition_slots + missing_edition_slot_count`
with `unavailable_edition_clocks` separate from `missing_edition_slots` (no
double-counting), and both write and read paths reject invalid `edition.status`
values; and
(6) `ReadPaperObservationsWithIntervals` verifies that every parsed record's
`slot_clock` UTC date matches its `YYYY-MM-DD.jsonl` filename, surfacing
misplaced records as anomalies instead of silently skipping or accepting them.

Why: DeepSeek review of `2de251ec91` found that Store B damage could silently
omit stories from `observed` editions or abort without durable `unavailable`
records, backlog write errors blocked hourly editions, coverage double-counted
`unavailable` slots as `missing`, and misplaced UTC-day lines were undetected.

Proof: Precommit diagnosis claim `20261230T0503Z-k27-edition-damage-repro`
settled true on disposable PostgreSQL 17 against `2de251ec91` before the fix
(genuine empty control passed; all 16 defect subtests failed). Post-fix
sequential uncached PostgreSQL runs (`GOMAXPROCS=2 go test -p=1 -race -count=1
-run 'TestPaperObservation|TestHostPaperObligations' ./internal/platform/`),
`go vet ./internal/platform/... ./cmd/corpusd/...`, `scripts/check-entries
--base 2de251ec91`, and `scripts/check-doc-standing --base 2de251ec91` all pass
locally. Not yet reviewed by independent seats, run on CI, or proved live on
staging (`choir.news`).

Replaced: Silent omission of corrupt/duplicate `has_version` edges, damaged
publication metadata, zero-version published rows, and missing/tombstoned
versions; unrecorded raw errors on version metadata/manifest damage and
scheduler build failures; early return on backlog write failure before edition
attempt; double-counting of `unavailable` edition slots in
`missing_edition_slots`; and unvalidated UTC day placement on ledger reads.

## Scope and rollback

The edition changes affect host observations and their ledger. The
shared query validation also changes the capture readiness and embedding
usage HTTP handlers. Direct capture readiness reads reject inverted
or empty intervals. These fixes leave the database schema, public front
ranking and gateway unchanged.

Undo: Revert the manifest and query validation
follow-ups in reverse order before reverting the edition damage changes.
Keep prospective baseline files from different versions separate.

The observer checks supplied visibility and route fields for string values
before applying the existing public route predicate. Merged stories stay
off the front. Unknown Autopaper parent states refuse the snapshot.
A missing external manifest now follows the same refusal path as a
missing object, including when hydration wraps the file error. Before
this follow-up, two regression cases yielded false quiet editions and
a third surfaced a raw storage error. Revert the follow-up to undo these
three classifications. Empty and route-only policy objects remain valid exclusions. Explicit null fields refuse the observation. Live ranking and access decisions are unchanged.

All four producer handlers now parse raw queries once, reject repeated
parameters and reject blank or zero timestamps. Capture windows must
be ordered. In tests before the change a blank at selected live data,
and a tombstoned first version edge made revision two appear first.
The observation reader now refuses such chains and rejects repeated
visibility or route fields while decoding the selected manifest.
Revert the shared query and chain validation commit to undo this step.

A version with a tombstoned manifest link or repeated outer access_policy
now produces an unavailable observation. Both fixtures previously produced
an observed edition. The tests include valid public and nonpublic objects,
duplicate string fields and repeated embedding query parameters. The public
reader stays unchanged. Revert this manifest validation commit to undo it.
