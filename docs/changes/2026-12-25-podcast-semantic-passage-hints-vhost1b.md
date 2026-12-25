---
date: 2026-12-25
title: Podcast semantic passage hints (V-Host-1b) and Clips limit 300
class: orange
---
What: Added host-internal `POST /internal/platform/operator/podcasts/passage-hints` in `corpusd` (proxied at `POST /api/platform/operator/podcasts/passage-hints` under `operator:podcasts`) that reuses stored `vec_story_passages` embeddings to search `vec_podcast_passages` with zero embedder calls, returning bare `ep-...` IDs filtered to live featured episodes and optional `[since, until)` UTC date bounds. Wired `podcastworker` (`Client.PassageHints` in 25-story batches, `Matcher.Run` optional `PassageHintBackend`, `matcherAlgoVersion = "full-segment-v5"`, `MatchReport.Hints`, digest tracking with BM25-only fallback on hint unavailability), raised `Client.Clips` `limit` from `200` to `300`, aligned `candidates.go` `episodesAfterStory` to `48h`, and added a mid-batch `podcastCache.reset()` test in `internal/platform/podcast_prune_test.go`.
Why: BM25 top-K misses semantically related podcast passages that paraphrase a story, and `limit=200` truncated 50-route clip reads once stories could hold up to 6 clips each. Reusing stored story vectors removes the need for any additional embedding API calls.
Proof: not proved live yet; verified locally with targeted `-race` suites across `internal/platform`, `internal/proxy`, `internal/podcastworker`, and `internal/podcastmatch`.
Replaced: `Client.Clips` `limit=200`, `candidates.go` `episodesAfterStory = 6h`, and BM25-only `MatchSubjects` call inside `podcastworker/matchauto.go` (`full-segment-v4`).
Undo: revert this commit (zero schema or stored-format changes; guests cannot reach the route).
