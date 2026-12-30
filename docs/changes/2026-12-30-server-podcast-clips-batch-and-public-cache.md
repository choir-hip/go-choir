---
date: 2026-12-30
title: Batch podcast-clips route access checks and add public resolve/front Cache-Control
class: orange
---

What: Replaced the per-story N+1 `latestVersionIsPublic` loop in `recentPodcastStoryRoutes` (`internal/platform/podcast.go`) with batched `latestVersionsArePublic` using chunked `publishedVersionsOf`, `og.GetObjects`, and `oldestManifestsOf` (`SELECT DISTINCT ON (from_id) ... ORDER BY from_id, created_at ASC, edge_id ASC`, matching `frontManifest` even when a version has multiple live `has_manifest` edges without failing the batch). Tombstone filtering on versions and manifests is strictly fail-closed (stricter than the prior sequential helper), while preserving access-policy, ordering, cutoff, deduplication, and scan-cap rules. Added stale-while-revalidate (`podcastReadCacheStaleTTL = 5m`, `podcastReadCacheTTL = 30s`) to `podcastReadCache.do` (`internal/platform/podcast_read.go`) while preserving `reset()` generation fencing so writes and delistings never serve stale data. Added HTTP `Cache-Control` headers in `internal/proxy/platform_public.go`: `public, max-age=60, stale-while-revalidate=300` on 200 `/api/platform/publications/resolve` (`no-store` for `view=nav` and every error response including 400, 404, 405, and 502) and `public, max-age=30, stale-while-revalidate=120` on 200 `/api/platform/publications/front` (`no-store` on every error response including 400, 405, and 502). Documented the measured numbers in `docs/problems/exact3-slow-boot-and-article-load-2026-12-30.md`.

Why: `GET /api/platform/podcast-clips?limit=200` took 2.6-4.8s TTFB on cache miss because `recentPodcastStoryRoutes` ran 4 sequential DB round trips per story across hundreds of 72h stories every 30s, stalling Exact 3 Web and Mobile boot (3.6s Mac / 7.3s 4x CPU). Public `/api/platform/publications/resolve` and `/api/platform/publications/front` emitted no `Cache-Control` header, forcing full network round trips on article reopen and back-navigation.

Proof: Local uncached Go test suites (`go test -count=1 ./internal/platform/...` and `go test -count=1 ./internal/proxy/...`), including query-count batching, multi-`has_manifest` oldest-edge selection, corrupt/missing/tombstoned manifest and version fail-closed handling, duplicate-route suppression, stale-while-revalidate/reset-fence, and exact `Cache-Control` / `no-store` error tests, plus `scripts/check-entries` and `scripts/check-doc-standing`. Staging TTFB and live Paper health proof pending deploy.

Replaced: Sequential per-story `latestVersionIsPublic` loop in `recentPodcastStoryRoutes`, blocking-only TTL expiry in `podcastReadCache.do`, and omitted `Cache-Control` headers on public resolve and front proxy responses.

Undo: Revert this commit (`git revert <sha>`). No schema, storage, or wire-format changes.
