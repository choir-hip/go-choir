# Editorial overlay parity, work scope and front policy evidence (2026-12-27)

Local-only evidence on the storage-redesign working branch. No live Paper
data or private store was read and no production ranking policy changed.
Test command: `GOTOOLCHAIN=go1.26.10 GOFLAGS=-mod=mod go test
./internal/frontoverlay ./internal/editorial ./internal/platform`.

## Production `ListFrontStoriesInSection` vs editorial replay

`internal/platform/editorial_replay_section_overlay_test.go`
(`TestEditorialReplayMatchesProductionSectionOverlayPaginationAndIdentity`):

- Disposable production-schema PostgreSQL fixture (control + graph) mutated
  only through real `PublishTexture` and `MergeDuplicatePublication`.
- Sealed local scores file (`0444`) with a fixed mtime; its SHA-256 is checked
  before, during and after reads and equals both the editorial witness
  `score_file_sha256` and the `score_file_sha256` in every story score basis.
- Fixed head (`cursor.HeadSequence`/`HeadDigest`), epoch and explicit clock
  shared by production service `frontClock` and witness `Clock`.
- Production `ListFrontStoriesInSection` compares against incremental,
  `FullWitness`, rebuilt and isolated-migrated editorial witnesses on every
  row field (title, route, updated time, version count, revision identity,
  depth, prominence value/presence/source, promo, primary section, all
  sections, fallback), ranked order, score bits, demotion, lead eligibility
  and lead placement.
- Pagination was forced across batches (`frontSectionBatchSize = 2`, page
  limit 2) for unfiltered plus `world`, `us`, `sports`, `business`, `culture`
  and `health`: cursor follows `NextCursor`, no duplicates or skips, each row
  belongs to the filter, updated-at order does not regress, and the complete
  set ranked with `frontrank.RankScored` matches the section-filtered witness.
- Overlay states verified at the same clock: fresh applied (explicit zero
  overrides manifest .7; manifest explicit zero preserved when overlay row has
  no prominence; missing manifest score stays absent; old-revision score row
  applies to latest v2 per production policy), stale (>24h) ignored by both
  (legacy `world` section accepted-but-empty, new-list `sports` refused as
  invalid; production `ErrInvalidFrontSection`, witness `ErrInvalidSection`),
  and missing overlay ignored by both.
- Manifest change/supersession: harbor v1 (.8) -> v2 (.2, new body) with
  historical `revision:...v1:superseded_by:...v2`; overlay row revision 1
  applies to v2 as production does; overlays and manifest values stay distinct
  by source.
- Same-event duplicate: two distinct documents with identical title/body and
  sections; explicit production merge marks the duplicate `state=merged`, it
  is omitted by production and recorded as `state_merged` exclusion by the
  witness while the survivor remains.

`internal/editorial/overlay_dependency_test.go` additionally proves stale,
missing, corrupt, wrong-version and SHA-mismatched overlays, section filter
accounting, explicit zeros and full/rebuilt/migrated parity without the
database fixture.

## Dependency-scoped recomputation

`internal/editorial/overlay_dependency_test.go`
(`TestWorldEventRecomputesOnlyDependentPublicationsWithFullParity`), with a
materialization-call hook:

| Applied event | Publications materialized |
| --- | --- |
| 12 historical publications seeded | not asserted |
| Forecast for `doc-shared` (two publications share it) | `pub-shared-a`, `pub-shared-b` only |
| Settlement of that forecast | `pub-shared-a`, `pub-shared-b` only |
| Forecast for `doc-0` | `pub-0` only |
| Citation between `doc-0` and `doc-shared` forecasts | `pub-0`, `pub-shared-a`, `pub-shared-b` |
| Unrelated edge kind (`references`) | none |
| Unknown object kind | none |
| Settlement for `doc-9` before its forecast | none |
| Later forecast for `doc-9` | `pub-9`, including the earlier settlement via indexed join |

The final incremental witness equals `FullWitness`, rebuilt projection and
`MigrateRebuildDerived` witness (same cursor/head/clock), including the
out-of-order settlement. New indexes are `editorial_event_docs`,
`editorial_wm_refs`, document indexes and publication/kind sequence indexes;
schema is `choir.editorial-projection.v3` (old v2 refused).

## Sports routing and same-event duplicate policy trace

`internal/platform/front_policy_trace_test.go`, disposable fixture with the
house section list (threshold 0.5):

| Story | SectionP | Primary / Sections / Fallback | Section pages |
| --- | --- | --- | --- |
| League final | sports .93, world .55, us .20 | `sports` / `[world sports]` / false | world, sports |
| Cross-border cup | world .81, us .73, sports .66 | `world` / `[world us sports]` / false | world, us, sports |
| Watch guide | sports .44, culture .42, us .10 | `sports` / `[sports]` / true | sports |
| Stadium bill | us .82, politics .75, sports .62 | `us` / `[us politics sports]` / false | us, politics, sports |

Current policy, not a bug: membership is every section at/above threshold;
primary is the highest probability among members (ties earlier list order);
none-above-threshold falls back to the highest-probability section and is
marked `section_fallback`. A sports story can therefore be primary World or
U.S. and still appear in the dedicated Sports section. Legacy scores files
(no `section_list`) only keep the four legacy ids (`world`, `us_politics`,
`business`, `tech_ai`): a legacy `section:"sports"` label is dropped and
`?section=sports` is `ErrInvalidFrontSection`; this is existing compatibility
policy, and dedicated sections require a published house list. Existing
`TestFrontSectionHandler` expects that refusal.

Same-event duplicates (`TestFrontSameEventDuplicateEligibilityPolicy`): two
distinct source documents with the same title/body are two publications and
both are eligible in front and section pages; a newer version of one source
document stays one publication (v2, version_count 2). No same-event or
URL/content dedup happens in the front read path. Only an explicit reversible
`MergeDuplicatePublication` hides the duplicate (`state=merged`); unmerge
restores both immediately.
