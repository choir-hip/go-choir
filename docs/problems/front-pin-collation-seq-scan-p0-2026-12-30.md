# Problem: Committed Front Edition `frontPin` Full-Scans `og_edges` 3× per Story (P0 Live Front Timeout)

- **Date:** 2026-12-30
- **Standing:** live problem (fixed in same change)
- **Impact:** P0 — `GET /api/platform/publications/front?limit=5` regressed from ~220 ms to 2.9–3.6 s the instant the first committed `choir.front_edition` (`edition-2026-12-30-front-1`, 2 entries) was published at `2026-12-30T23:50:10Z`, causing `scripts/check-live-paper-health` (2.5 s timeout) to fail with `P0 BROKEN: front page unavailable: timeout`.

## Evidence

1. Live `scripts/check-live-paper-health` on `node-b` reported `P0 BROKEN: front page unavailable: timeout` while the Paper VM itself was healthy (`HTTP 200 status=ready`, `routing: 38 progress line(s)`, `0 OOM kills`, `0 open paper alerts`).
2. Measuring `https://choir.news/api/platform/publications/front`:
   - `limit=1` (1 committed edition entry): `1.26 s` TTFB.
   - `limit=5` (2 committed edition entries): `2.89–3.58 s` TTFB (~`1.5 s` per entry).
3. Live `EXPLAIN ANALYZE` of `frontPin` (`internal/platform/front_edition.go:218-229`) on Node B's `graph` PostgreSQL database:
   - Total execution time: **`1,825.718 ms`** for a single story.
   - Three separate full sequential scans of all **4,656,483 rows** of `og_edges`:
     - `Parallel Seq Scan on og_edges ev`: `382.1 ms` (`Filter: from_id::text = '...'::text COLLATE "C"`).
     - `Parallel Seq Scan on og_edges em`: `414.1 ms`.
     - `SubPlan 1` (`SELECT count(*) FROM og_edges WHERE from_id=p.canonical_id`): `1,022.2 ms` (`Rows Removed by Filter: 4656481`).
4. `information_schema.columns` confirmed the schema collation mismatch:
   - `og_objects.canonical_id`: `text`, `collation_name = 'C'`
   - `og_edges.from_id`, `og_edges.to_id`: `text`, default collation (`""`)
   - Joining `og_edges.from_id = og_objects.canonical_id` forced PostgreSQL to apply `COLLATE "C"` to `og_edges.from_id`, disqualifying `idx_og_edges_from` (which uses the default collation).
5. Re-running `EXPLAIN ANALYZE` on Node B with `from_id` bound directly to the string parameter (`pubID` / `versionID`, matching `og_edges.from_id`'s collation) used `idx_og_edges_from` for all three lookups and cut execution time from **`1,825.718 ms` to `0.276 ms`** (**6,615× faster**).

## Belief

Binding the already-known `pubID` and `versionID` directly on `og_edges.from_id = ?` and `ev.to_id = ?` (just as line 270's `has_policy` query already does) restores `idx_og_edges_from` index scans on PostgreSQL without changing query semantics or requiring a schema/index migration, dropping live `front?limit=5` from ~3.5 s back under 100 ms and clearing `P0 BROKEN`.

## Remaining Error

Other internal queries that join `og_edges.(from_id|to_id) = og_objects.canonical_id` (such as background sweeps) should be audited separately if they appear in slow-query traces; `frontPin` is the only public front-page read affected.
