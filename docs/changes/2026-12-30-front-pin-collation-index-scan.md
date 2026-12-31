---
title: Fix P0 frontPin collation-mismatch Seq Scans on og_edges (1,825 ms -> 0.28 ms/story)
date: 2026-12-30
class: orange
rollback: revert
---

What: Updated `frontPin` (`internal/platform/front_edition.go`) to extract `frontPinSQL` and bind the already-known `pubID` and `versionID` directly on `og_edges.from_id = ?`, `ev.to_id = ?`, `v.canonical_id = ?`, and `route.metadata::jsonb->>'target_id' = ?` instead of joining `og_edges.from_id = og_objects.canonical_id`. Added Postgres `EXPLAIN` regression test `TestFrontPinUsesEdgeIndexWithoutCollationSeqScan` in `internal/platform/front_edition_test.go` and problem record `docs/problems/front-pin-collation-seq-scan-p0-2026-12-30.md`.

Why: Once the first committed `choir.front_edition` (`edition-2026-12-30-front-1`) was published at `23:50:10Z`, `GET /api/platform/publications/front` switched to `listFrontEdition` → `frontPin`. Because `og_objects.canonical_id` uses `COLLATE "C"` while `og_edges.from_id` uses default collation, joining them disqualified `idx_og_edges_from` and triggered three full 4.65M-row `Seq Scan on og_edges` per story (`1,825 ms`/story on Node B, `2.9–3.6 s` for `front?limit=5`), breaking `scripts/check-live-paper-health` (`P0 BROKEN: front page unavailable: timeout`).

Proof: Live Node B `EXPLAIN ANALYZE` proved `1,825.718 ms` → `0.276 ms` (6,615× speedup) using `idx_og_edges_from`; `TestFrontPinUsesEdgeIndexWithoutCollationSeqScan` and all `front_edition_test.go` tests pass against PostgreSQL; post-deploy live proof pending staging rollout and `scripts/check-live-paper-health`.

Replaced: Collation-mismatched `og_edges.from_id = p.canonical_id` / `v.canonical_id` joins in `frontPin`.

Undo: `git revert` the commit.
