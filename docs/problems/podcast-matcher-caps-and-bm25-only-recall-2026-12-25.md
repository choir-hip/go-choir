# Podcast matcher hard-caps stories at 3 clips and 6 h post-story window (2026-12-25)

Standing: built | kind: happened | settled-by: live Autoradio density metrics and claim 20261225T1720Z-podcast-matcher-v4-raises-clips-per-story

Mutation class: orange.

## Problem

Read-only traces against live `choir.news` and `node-b` on 2026-12-25 showed:

- `choir.podcast_episode`: 267 episodes in 24 h (`3,115` in 7 d); transcripts
  are `100%` caught up (`267/267` in 24 h, `3,112/3,115` in 7 d).
- Public 72 h front: `42` clips across `20` stories (`28` shows, `160.1 min`).
- `clips_per_story_hist`: `{1: 7, 2: 4, 3: 9}` — **`45%` of clipped stories are
  hard-capped at `3` clips**.
- The top clipped shows are hourly 3–5 minute news bulletins (`AP Newswatch`,
  `Six O'Clock News`, `NPR News Now`, `Bloomberg News Now`).

## Cause

`podcastmatch.DefaultParams` (`internal/podcastmatch/auto.go:99-103`) ships:

- `PerStory: 3`, blocking a 4th–6th distinct episode on major stories even
  after the server/programme caps rise to 6.
- `After: 6 * time.Hour`, rejecting daily and weekly analysis podcasts
  published 8–48 h after a story's last update.
- `TopK: 12`, limiting BM25 passage candidates judged per story before rules.

In addition, `podcastmatch.MatchSubjects` only accepts BM25-ranked windows and
has no clean funnel for semantic vector passage candidates from
`SearchVectorPodcastPassages` (`internal/platform/vector_search.go`).

Finally, `internal/podcastworker/matchauto.go` caches matched stories by
`matcherAlgoVersion = "full-segment-v3"`, so unchanged front stories would not
re-match under widened parameters without a version bump.

## Belief & Fix

Raising `DefaultParams` to `PerStory: 6`, `After: 48 * time.Hour`, and
`TopK: 24` while keeping every precision gate unchanged (`MinScore`,
`MinMargin`, `MinEntities`, `MinEntityShare`, `MinNameShare`, `MinTopic`,
`MinFocus`, `RareDF`, `RareTermDF`, `MaxOthers`, sentence edges, ad filter)
lets deep-analysis shows published up to 48 h after a story update compete and
lifts the 3-clip story ceiling.

Adding `PassageHint` and `MatchSubjectsWithHints` creates a single gated funnel
for upcoming V-Host-1b vector passage candidates: hinted spans are resolved,
deduped against BM25 hits, and passed through the exact same `judge()` and cap
rules.

Bumping `matcherAlgoVersion` to `"full-segment-v4"` forces one clean re-match
of cached front stories on rollout.

## Remaining Error

**Landing-order prerequisite:** this change must land strictly **after** Slice 1
(`3cd58e6ef`, raising `podcastClipsPerStory` from `3` to `6`). Otherwise the
matcher sees at most `3` held clips from the public read while allowing `6`,
writing clips that are never shown and potentially displacing older entries in
the 12-clip index.

`podcast-worker` does not yet have an HTTP route or client call to fetch
`SearchVectorPodcastPassages` hints from `corpusd`; that cross-service wire-up
(`V-Host-1b` Slice 2b) follows once Slice 1 lands, alongside raising
`internal/podcastworker/client.go:358` `Clips()` `limit=200 -> 300` (50 routes ×
6 clips) so held-clip reads cannot truncate above 4 clips/story average. Note
also that manual `internal/podcastworker/candidates.go:31` still keeps
`episodesAfterStory = 6h`. This change alone also does not expand the `502`
feed catalog or tune per-programme airtime share.
