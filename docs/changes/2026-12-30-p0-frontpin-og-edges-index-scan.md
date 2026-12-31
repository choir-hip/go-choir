---
date: 2026-12-30
title: P0 fix frontPin and publicEventStories og_edges collation seq scan on live Front editions
class: orange
---

Why: After the first live global `choir.front_edition` (`edition-2026-12-30-front-1`, 2 entries) committed on staging (`848ac0e1b1`), `GET /api/platform/publications/front` latency jumped from 0.376s to 4.57s–4.83s, tripping `scripts/check-live-paper-health` (`P0 BROKEN: front page unavailable: timeout`) and timing out Choir Desk V4's 3s front probe. Live `EXPLAIN ANALYZE` on Node B PostgreSQL showed `frontPin` executing three 4.65M-row sequential scans of `og_edges` per story because `og_objects.canonical_id` is `COLLATE "C"` while `og_edges.from_id` uses the database default non-C collation, disqualifying `idx_og_edges_from`. `publicEventStories` had the same `og_edges.from_id = o.canonical_id` join.

What:
- `internal/platform/front_edition.go`: Bind the already-computed `pubID` and `versionID` parameters directly to `og_edges.from_id = ?` (subquery, `ev`, and `em`), `ev.to_id = ?`, `v.canonical_id = ?`, and `route.metadata::jsonb->>'target_id' = ?` in `frontPin` (preserving `FOR SHARE OF route,p,ev,v,em,m` and identical validation semantics). Live `EXPLAIN ANALYZE` on Node B drops from `6,487.7 ms` to `0.979 ms`.
- `internal/platform/event_projection.go`: Switch `publicEventStories` and `publicEventCaptures` to direct parameter-bound `IN (?, ...)` queries on `og_objects` and `og_edges` (both `FOR SHARE` when locking, requiring every story ref to have a live `has_policy` edge) so `og_edges.from_id` uses `idx_og_edges_from` under non-C collations without a cross-collation join or `jsonb_object_keys` Hash Semi Join Seq Scan.
- `internal/platform/front_pin_plan_test.go`: Add a PostgreSQL `EXPLAIN` regression test under `nonCCollation` with 20,000 seeded `og_edges` rows + `ANALYZE` proving zero `Seq Scan on og_edges` for `frontPin`, `publicEventStories`, and `publicEventCaptures`.
- `docs/problems/front-edition-pin-seq-scans-og-edges-collation-2026-12-30.md`: Record the live P0 problem, Node B `EXPLAIN ANALYZE` evidence, belief, and fix.

Replaced: Cross-collation `og_edges.from_id = <og_objects>.canonical_id` joins in `frontPin` and `publicEventStories`.

Proof: not proved on staging yet. Local uncached Nix Go 1.26.10 regression tests (`TestFrontPinAndPublicEventStoriesAvoidEdgeSeqScanUnderProductionCollation`, `TestFrontEdition*`, `TestEventProjection*`), live read-only Node B `EXPLAIN ANALYZE` (`6,487.7 ms` -> `0.979 ms`), and repo gates passed; GitHub Actions CI and live staging proof (`scripts/check-live-paper-health` exit 0, `GET https://choir.news/api/platform/publications/front?limit=30` < 1s) pending deploy.

Undo: Revert this commit. Zero DDL, wire-format, or guest-security changes.
