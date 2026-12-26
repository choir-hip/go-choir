---
date: 2026-12-26
title: Match podcast episodes to a week of front stories
class: orange
---
What: A story is matchable, and its clips are eligible for the unfiltered read, for 168 hours after its last update. That read returns at most `limit` clips (180 by default, 300 at most), so an eligible clip can be left out. The matcher and the candidates file take episodes published from 48 hours before an update to 168 hours after it, passage hints included. The matcher and repair pass read up to 2,000 front stories across 20 pages. The transcription queue looks back 336 hours by episode publish time, in `ServeConfig` and in both commands' `--since-hours` default; how much of each RSS feed is read is unchanged. Version v6 invalidates old match fingerprints once.

Why: The 800-story request and three-day window missed older coverage, and episodes recorded days after publication failed the time rule. A 2,000-story request returned 1,000 because the client stopped after ten pages. The commands' flags defaulted to 72 and overrode the longer queue default.

Proof: Not proved live.

- Tested in code: pagination, both commands' real flag wiring, the candidates bounds, passage-hint time bounds, and one run of `Matcher.Run` over the real platform routes. That run expects a story updated 160 hours ago to be matched and in the unfiltered read (`limit=300`), and one at 169 hours to get no matcher clip (named-route read) and, after a direct clip write, to stay out of the unfiltered read.
- Pending: the named-route check and the status check on that read were added without a build or test run; lane CI runs them. Nothing is measured or observed on staging.

Bounds: Coverage is not complete. 2,000 stories (1,822 live in the measured week), 3,000 listed episodes, 5,000 scanned publication rows, and at most 180 clips by default and 300 at most in one unfiltered read. Passage-hint and unfiltered-read cost grew and is unmeasured; see section 3.7 of `docs/design/podcast-clips-2026-11-15.md` for the risks and the measurements needed.

Rollout risk: v6 changes the match fingerprints, so the first matcher pass rescores nearly everything, over a wider window. The 336-hour queue lookback also admits more backlog, which could delay transcription of fresh episodes. Neither is measured; measure matcher run time and requests, and queue depth and lag, after rollout.

Replaced: Three-day queue lookback and front reads, 48-hour post-update matching and v5 fingerprints. Precision thresholds stay unchanged.

Undo: Revert this commit. The previous matcher recomputes its fingerprints.
