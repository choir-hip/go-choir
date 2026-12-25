---
date: 2026-12-25
title: Podcast matcher raises density defaults and adds gated hint funnel
class: orange
---
What: Raised `podcastmatch.DefaultParams` in `internal/podcastmatch/auto.go` from `PerStory: 3`, `After: 6h`, `TopK: 12` to `PerStory: 6`, `After: 48h`, `TopK: 24`, keeping every precision gate unchanged. Added `PassageHint` (documenting `FirstSeg: -1, LastSeg: -1` for time-only hints) and `MatchSubjectsWithHints` (with `Match` and `MatchSubjects` delegating with `nil` hints) so candidate spans discovered outside BM25 top-K (for upcoming V-Host-1b `SearchVectorPodcastPassages` recall) resolve by segment indices or `[StartSec, EndSec]`, deduplicate against BM25 hits, and run through the identical `judge()` and cap pipeline. Bumped `matcherAlgoVersion` in `internal/podcastworker/matchauto.go` from `"full-segment-v3"` to `"full-segment-v4"` so existing cached front stories re-match once under the wider post-update window and clip cap. Updated `TestH1_CapsCountWhatTheServerHolds`, `TestCD5_ShortHeldClipUpgradesWithoutExceedingCap`, and `TestFullSegmentV4InvalidatesPersistedFullSegmentV3State` to exercise the new `6` / `v4` defaults and added `internal/podcastmatch/density_hints_test.go`. **Prerequisite:** must land strictly after Slice 1 (`3cd58e6ef`, raising `podcastClipsPerStory` to `6`); follow-up Slice 2b raises `internal/podcastworker/client.go:358` `Clips()` `limit=200 -> 300` for 50 routes × 6 clips.

Why: Live traces on 2026-12-25 showed 45% of clipped front stories capped at 3 clips (`{1: 7, 2: 4, 3: 9}`) and top shows skewed toward hourly 3–5 minute bulletins because `After: 6h` dropped daily/weekly analysis episodes published 8–48 h after a story update. Even with Slice 1 raising read and programme caps to 6, the matcher itself stopped at 3 clips per story.

Proof: Not proved live yet; live proof is tracked by `20261225T1720Z-podcast-matcher-v4-raises-clips-per-story`. Local unit/race verification runs `internal/podcastmatch/...` and `internal/podcastworker/...` with `-race` covering 6-clip acceptance and 7th `RuleCap` refusal, 24h–44h acceptance and 52h `RuleTime` refusal, hinted-passage admission past BM25 `TopK=1` with deduplication and gate enforcement, and `full-segment-v3` -> `full-segment-v4` state invalidation.

Replaced: `DefaultParams` `PerStory: 3`, `After: 6h`, `TopK: 12`, BM25-only candidate list in `MatchSubjects`, and `matcherAlgoVersion = "full-segment-v3"`.

Undo: Revert this commit; no stored DB schema or tape format changed (`matcherAlgoVersion` returns to `"full-segment-v3"`).
