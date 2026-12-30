# K27 fixed-clock Paper observations: silent edition damage omission, unrecorded build failures, coupled backlog/edition writes, coverage double-counting, and UTC day placement (2026-12-30)

Status: mitigated locally (pending independent seat review, CI, and staging deploy). Problem and structural assessment recorded before code changes, extending [paper-fixed-clock-observations-missing-2026-12-29.md](paper-fixed-clock-observations-missing-2026-12-29.md) and [paper-observations-edition-boundaries-2026-12-30.md](paper-observations-edition-boundaries-2026-12-30.md).

## Problem

DeepSeek review of `2de251ec91` (`internal/platform/paper_observations*.go`) found six structural host-evidence defects where Store B damage or scheduler failures either silently omitted stories from an `observed` edition, left no durable cutoff record on disk, or misrepresented slot coverage:

1. **Corrupt or duplicate `has_version` edges silently skipped (`paper_observations.go:1229-1247`):**
   `paperObsTxReader.publishedVersions` `continue`s past corrupt `edge.Metadata` JSON, non-positive `revision <= 0`, and duplicate `revision` entries (and does not check empty `edge.ToID`). Under `PublishTextureToGraph` producer semantics (`publication_graph.go:564`), every published revision writes one unique `has_version` edge with `{"revision": N}` (`N >= 1`) and a non-empty version canonical ID. Silently skipping corrupt or duplicate edges drops or hides revisions in both the edition snapshot and interval availability events.
2. **Damaged publication metadata, zero-version published rows, missing/tombstoned versions, and corrupt version metadata/manifests silently skipped or thrown as unrecorded errors (`paper_observations.go:1798-1869`):**
   - `observePublicationSnapshotTx` returns `ok=false, err=nil` (silent skip) on corrupt `choir.publication` metadata JSON, on a published Autopaper row missing `route_path`, on a published Autopaper row with zero `has_version` edges, and on `objectgraph.ErrNotFound` for a version object referenced by `has_version` (and does not check `vObj.Tombstone`).
   - Meanwhile, `decodeVersionMetadata` failures and `frontManifest` missing/tombstoned/corrupt/duplicate-manifest failures return raw Go errors instead of typed `unavailable` edition reasons, so `ObservePaperEditionCutoff`/`ObservePaperEditionNow`/`RunSlot` fail without persisting a typed `unavailable` cutoff record (while `collectPaperAvailabilityEventsTx` collapsed DB errors into `edition_events_unreadable_manifest`).
3. **Scheduler `RunSlot` returns without persisting `unavailable` on edition build failures (`paper_observations_schedule.go:187-194`):**
   If `observePaperEditionLiveSlot` returns an error (such as a DB/snapshot query error), `RunSlot` returns immediately without clearing cached `lastEditionDigest`/`lastSampleClock` and without recording an explicit `unavailable` `edition_cutoff` (`edition_observation_failed`). On disk, an errored edition slot is indistinguishable from scheduler downtime, and stale predecessor state survives in memory.
4. **Backlog write failure aborts the hourly edition cutoff attempt (`paper_observations_schedule.go:126-135`):**
   On an aligned edition boundary, a failure in `ObservePaperBacklogSample` (other than future-clock refusal) or `RecordPaperObservation(blRec)` returns early before the edition cutoff is even attempted, unnecessarily coupling backlog durability to edition capture.
5. **Coverage double-counts recorded `unavailable` edition slots as `missing_edition_slots` (`paper_observations_store.go:23-36, 367-379`):**
   `ReadPaperObservationsWithIntervals` incremented `UnavailableEditionSlots` *and* appended the same slot into `MissingEditionSlots`, breaking the partition (`ObservedEditionSlots + UnavailableEditionSlots + len(MissingEditionSlots) > ExpectedEditionSlots`) and preventing callers from distinguishing recorded `unavailable` cutoffs from genuinely unrecorded (downtime/rejected) slots. Also `RecordPaperObservation` and `ReadPaperObservationsWithIntervals` did not reject invalid `Edition.Status` values outside `observed`/`unavailable`.
6. **UTC day placement is not validated on read (`paper_observations_store.go:238-250`):**
   `RecordPaperObservation` files records by `slotTime.UTC().Format("2006-01-02")`, but `ReadPaperObservationsWithIntervals` never verified that each parsed record's `slot_clock` UTC date matches the `YYYY-MM-DD.jsonl` file it was read from. A misplaced record in the wrong UTC day file could be silently skipped (when outside `[from, to)`) or silently accepted in multi-day queries without raising an anomaly.

## Structural assessment

The root cause is **inconsistent classification across three distinct states**:
- **Genuine empty / non-eligible** (cleanly excluded; yields `edition.status = "observed"`, `stories = []` when no Autopaper stories qualify): zero publications, non-Autopaper (`owner`/`opinion`/unlisted owner), non-`published` live front rows (`merged`/`yanked`), private `access_policy`, or future-only versions (`published_at > sample_clock`).
- **Store data damage** (must NEVER be silently omitted from `observed`, and must consistently yield a typed `edition.status = "unavailable"` record with `quiet_interval = false`, `stories = []`, and `backlog = nil` on scheduled slots): corrupt publication metadata, published Autopaper row with missing `route_path` or zero versions, corrupt/duplicate `has_version` edges, missing/tombstoned version objects, corrupt version metadata or `published_at`, and missing/duplicate/corrupt/tombstoned manifests.
- **Infrastructure / operational failure** (DB/query/context error, corrupt/unreadable predecessor ledger, or backlog write failure):
  - `publishedVersions` and `frontManifest` separate data damage (typed reason string) from infrastructure errors (`error`).
  - `RunSlot` decouples backlog sampling/recording from the hourly edition attempt (returning joined errors when backlog fails while still executing and recording the edition cutoff), and on any non-future-clock edition build error clears cached predecessor state and durably records an explicit `unavailable` cutoff (`edition_observation_failed`, `backlog: nil`) before returning the error.
  - `PaperObservationCoverage` cleanly partitions `ExpectedEditionSlots == ObservedEditionSlots + UnavailableEditionSlots + MissingEditionSlotCount`, with `UnavailableEditionClocks` listing recorded `unavailable` slots and `MissingEditionSlots` listing *only* unrecorded/missing slots.
  - `ReadPaperObservationsWithIntervals` validates UTC day placement (`slotAt.UTC().Format("2006-01-02") == day`) and valid `Edition.Status`, surfacing mismatches as ledger anomalies.

## Classification and protected surfaces

- **Class:** `red` (K27 host evidence).
- **Protected surfaces:** host K27 observation ledger (`<artifactsRoot>/paper-observations/YYYY-MM-DD.jsonl`), `corpusd` read-only Store B edition/interval observers (`internal/platform/paper_observations*.go`), and host-internal `/internal/platform/paper-observations*` routes.
- **Preserved invariants:** `2de251ec91` scope digest (`OwnerSetSHA256`, no raw `owner_ids`) and drift digest binding (`SlotDriftMS` covered by `content_sha256`); zero changes to schema/DDL, capture readiness, embedding usage, live front ranking, or gateway.
- **Rollback:** `revert` before prospective baseline collection; never mix records across incompatible evidence schema/coverage semantics.

## Belief and remaining error

Belief: separating genuine empty/non-eligible states from typed store-damage `unavailable` cutoffs, decoupling backlog writes from edition attempts, persisting typed `unavailable` on build failures, partitioning missing vs unavailable coverage, and enforcing UTC day placement eliminates silent omission and unrecorded failure modes on K27 host evidence.

Remaining error: local disposable PostgreSQL 17 sequential tests verify the host producer and HTTP routes, not live 7-day staging operation on `choir.news`.

### Structural follow-up on eligibility

The observer collapsed two questions into a boolean. Can we establish
eligibility from intact records? If so, does the story belong on this
front? A wrong-type access policy and an unknown parent state could
look like valid exclusions. The manifest reader also used a file error
check that misses wrapped missing-file errors from CAS hydration.
Classify integrity at the shared manifest boundary and before the parent
state exclusion. Keep the public route predicate unchanged. Test typed
refusals through the direct and scheduled paths alongside genuine private
and merged stories. Other storage errors must remain distinguishable.

The initial integrity check required visibility even though the publishing
API accepts an empty object or route alone. That would turn valid nonpublic
stories into a refusal. Validate the object and the types of supplied
fields separately from eligibility. A null route cannot prove public
access even though the public reader decodes it to a zero string.

### Shared evidence boundary

Three endpoints interpreted missing and malformed query values differently.
A blank historical at could silently select live data. Parse the complete
query once and require each supplied time to name one nonzero instant.
Apply the same interval ordering rule to capture readiness. Preserve
tombstoned version edges for chain validation because live-only filtering
can make a surviving second revision appear to be the first. A missing
edge with no tombstone outside the interval remains unprovable from the
surviving chain alone. The front checks the selected manifest and the
interval checks its events, without certifying every historical artifact.

### Manifest identity before decoding

The writer emits one manifest edge per publication version. A read that
discards a tombstoned link next to a live one cannot distinguish a
replacement from an intact history. Likewise the JSON decoder could
overwrite an entire access_policy before validating its fields. Check
cardinality before applying visibility at both layers. The observer
does not reconstruct a physically deleted link without surviving evidence.
