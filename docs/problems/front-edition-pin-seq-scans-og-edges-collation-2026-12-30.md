# Committed Front editions time out on `choir.news` because `frontPin` sequentially scans `og_edges` under production collation (2026-12-30)

Standing: built | kind: happened | settled-by: live Node B PostgreSQL EXPLAIN ANALYZE and TestFrontPinAndPublicEventStoriesAvoidEdgeSeqScanUnderProductionCollation

**Problem.** Immediately after the first live committed global Front edition
(`choir.front_edition:edition-2026-12-30-front-1`, 2 entries) committed on
staging (`848ac0e1b1`, 2026-12-30 23:50:17Z), `GET /api/platform/publications/front`
latency jumped from `0.376s` (`?section=world`, 30 stories) to `4.57s–4.83s`
for 2 stories. `scripts/check-live-paper-health` failed with
`P0 BROKEN: front page unavailable: timeout`, and Choir Desk V4
(`choirTelemetrySourceTimeout = 3s`) degraded to `"Front and Beat edition data unavailable."`
At 30 stories, latency would scale to ~70s.

**Evidence.** On Node B PostgreSQL (`graph`), `og_objects.canonical_id` is
`TEXT COLLATE "C"` (`internal/platform/corpus_schema.go:97`), while
`og_edges.from_id` uses the database default non-C collation and
`idx_og_edges_from` is indexed under that collation. Before this fix,
`frontPin` (`internal/platform/front_edition.go`) joined
`og_edges.from_id = p.canonical_id` (twice: `ev` and the `has_version` count
subquery) and `og_edges.from_id = v.canonical_id` (`em`). PostgreSQL promoted
each equality to `COLLATE "C"`, disqualifying `idx_og_edges_from` and running
three full sequential scans of 4,655,902 `og_edges` rows per story (`EXPLAIN
ANALYZE` on Node B: `6,487.7 ms` for one story). Binding the already-known
`pubID` and `versionID` text parameters directly to `og_edges.from_id = ?`
(and `ev.to_id = ?`) dropped the same live `EXPLAIN ANALYZE` on Node B from
`6,487.7 ms` to `0.979 ms` (`6,600x` faster, six pure B-tree index scans).
The same `og_edges.from_id = o.canonical_id` pattern existed in
`publicEventStories` (`internal/platform/event_projection.go`), and
`from_id IN (SELECT jsonb_object_keys(?::jsonb))` triggered a Hash Semi Join
`Seq Scan on og_edges` under non-C collation.

**Belief.** This is a query-collation substrate defect identical in root cause
to `entity-read-lists-no-stories-in-production-2026-11-20.md`: comparing
non-C `og_edges.from_id` directly against `COLLATE "C"` `og_objects.canonical_id`
prevents PostgreSQL from using `idx_og_edges_from`. Because `frontPin` already
computes `pubID` and `versionID` in Go and `publicEventStories`/`publicEventCaptures`
hold bounded canonical ID maps in Go, binding `og_edges.from_id` directly
against parameters (`=` / `IN (?, ...)`) restores index scans without DDL or
contract changes.

**Remaining error.** Other `og_edges` joins against `og_objects.canonical_id`
in background workers (`vector_worker.go`, `graph_events.go`) are not on the
synchronous public read path and are left out of this P0 patch; audit them
separately if background query latency rises.

**Fix.** Bind `pubID` and `versionID` parameters directly in `frontPin`
(`internal/platform/front_edition.go`), switch `publicEventStories` and
`publicEventCaptures` (`internal/platform/event_projection.go`) to query
`og_objects` and `og_edges` via explicit parameter-bound `IN (?, ...)` lists
(avoiding both the cross-collation join and `jsonb_object_keys` Hash Semi Join
seq scans), and add a PostgreSQL `EXPLAIN` regression test under
`nonCCollation` proving zero `Seq Scan on og_edges`.
