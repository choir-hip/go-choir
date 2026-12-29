# Editorial replay is isolated from Autopaper projection and production front ranking (2026-12-27)

Status: open; recorded before changing `internal/editorial`. Evidence is the
working-branch code at `37790c178f`/`9d479fab6b`; no live Paper data was read.

## Problem

`internal/editorial` claims to be a bounded incremental editorial projection
with fixed-head/fixed-clock witnesses, but its tests and reducer are a closed
synthetic model:

1. **The event vocabulary is invented, not Autopaper's projection events.**
   `Event.Kind` accepts only `revision.queued`, `revision.published`,
   `revision.corrected`, `revision.superseded`, `revision.withdrawn`,
   `forecast.recorded` and `score.recorded`. No production producer emits
   these kinds. They do not carry the production object-graph shapes
   (`choir.publication`, `choir.publication_version`, `choir.artifact_manifest`,
   `choir.wm_event`, `choir.wm_settlement`, `choir.wm_citation`) or decode a
   production `computerevent.ProjectionBatch` (`object_recorded` and
   `object_edge_recorded` ops).
2. **The witness uses a second, toy ranker.** `buildWitness` sorts by
   `leadScorePresent`, `leadScore`, `Section`, `StoryID`. It never calls
   `internal/frontrank`, never computes the production row fields
   (`version_count`, `route.bare`, `route.permalink`, `source_count`, `words`,
   `promo`, `section`, `sections`, `front_updated_at`), and cannot reproduce
   the production front-page policy (prominence × depth × 24 h half-life or
   recency fallback, demotion, lead eligibility, owner allowlist, publish mode,
   merged/withdrawn/tombstoned/private exclusions). It has no route or
   revision identity and no selection/exclusion reason for anything it leaves
   out.
3. **The tests cannot detect ranking drift.** They only compare
   `pkg.Witness` with `pkg.FullWitness` over the same synthetic structures, so a
   wrong ranker, wrong score or missing story still passes. No disposable
   production-schema fixture compares the result against the production
   `ListFrontStories` + `frontrank.RankScored` path at a fixed head and clock.
4. **Projection state has no source epoch and no guarded resume.** `Apply`
   accepts any event list and only checks duplicate op content; there is no
   epoch identity, no expected-cursor guard, and no refusal of a stale cursor
   or changed source epoch. `Cursor.Digest` also depends on batching, so two
   paths to the same canonical head do not produce the same cursor.
5. **The required edge cases are only partly covered.** There is no production
   settlement/supersession binding, no merge/private/withdrawal selection
   outcome, no explicit clock-only advance test over a production row set, no
   interrupted resume across a reopen with a cursor guard, and no pre/post
   isolated-migration comparison of witnesses and exact rollback.
6. **Nothing checks the fixed-head path against the real production database
   schema.** `internal/editorial` uses its own SQLite tables only. It has not
   been replayed from production-shaped publication objects/events or compared
   with the real PostgreSQL production-schema publication service.

## Evidence

- `internal/editorial/editorial.go`: `KindRevisionQueued` through
  `KindScoreRecorded`; `buildWitness`/`witnessStory` rank by `leadScore`;
  `Projection` schema has no epoch column; `Apply` has no expected-cursor
  parameter; `cursorDigest` hashes `BatchCount` and affected story names.
- `internal/editorial/editorial_test.go`: `baseEvents()` hand-builds the
  invented events; parity is only `inc == full` over the same synthetic input.
- `internal/platform/publication_front.go`: production selection reads
  `choir.publication` metadata (`state`, `publish_mode`, `owner_id`,
  `route_path`, `front_updated_at`, `merged_into`), `has_version` edges,
  `choir.publication_version` metadata, and the version manifest
  (`access_policy`, `prominence`, `body_doc`, `anchors`); it then applies
  `frontrank.RankScored` in `internal/platform/front_render_record.go` and the
  frontend/digest path.
- `internal/platform/publication_front_prominence_test.go` and
  `publication_merge_test.go` demonstrate the production behaviours the
  isolated package does not touch: per-revision prominence (including absent
  vs explicit zero), merge exclusion, private access policy, and owner/mode
  selection.
- `docs/definitions/choir-persistent-newsroom-2026-12-27.md` joint storage
  contract requires incremental commits with a cursor, time expiry, same
  lineage/head/clock/calibration/eligibility between full and incremental
  reads, exact ordered IDs/lead/sections/score basis/historical references,
  and proof at fixed head/clock.
- `docs/design/storage-redesign-first-slice-2026-12-27.md` §5 records that
  editorial projection/witness is not wired to production beats/front and
  §7 requires ranking parity at fixed head/clock.

## Belief

The editorial replay must ingest actual Autopaper projection batches
(`computerevent.ProjectionBatch` carrying production object/edge ops), derive
the production publication/version/manifest/forecast state, and build its
ordered witness by calling the production `frontrank.RankScored` on rows
shaped like production `FrontStory` rows. It must report every known
publication either in the ordered witness with route, revision identity and
score basis, or in an explicit exclusion list with the reason. Incremental
Apply, full rebuild, and a witness read from an isolated migrated copy at the
same head and explicit clock must agree, and must agree with the real
PostgreSQL production publication service on a disposable production-schema
fixture.

## Remaining error

- Until this is implemented, the editorial package proves only its own local
  algebra; it does not establish production ranking parity, route/revision
  identity, exclusion reasons, cursor/epoch refusal, or migration parity.
- Live activation and deployment are still out of scope; the production
  service is only a disposable test oracle.
