---
date: 2026-12-26
title: Match podcast episodes to a week of front stories
class: orange
---
What: A story is matchable, and its clips are in the unfiltered read, for 168 hours after its last update. The matcher and the candidates file take episodes published from 48 hours before an update to 168 hours after it, passage hints included. The matcher and repair pass read up to 2,000 front stories across 20 pages. The transcription queue looks back 336 hours by episode publish time, in `ServeConfig` and in both commands' `--since-hours` default; how much of each RSS feed is read is unchanged. Version v6 invalidates old match fingerprints once.

Why: The 800-story request and three-day window missed older coverage, and episodes recorded days after publication failed the time rule. A 2,000-story request returned 1,000 because the client stopped after ten pages. The commands' flags defaulted to 72 and overrode the longer queue default.

Proof: Not proved live. Tests cover pagination, both commands' real flag wiring, the candidates bounds, passage-hint time bounds, and one run of `Matcher.Run` over the real platform routes: a story updated 160 hours ago is matched and in the unfiltered read, one at 169 hours is neither.

Bounds: Coverage is not complete. 2,000 stories (1,822 live in the measured week), 3,000 listed episodes, 5,000 scanned publication rows, and at most 300 clips in one unfiltered read. Passage-hint and unfiltered-read cost grew and is unmeasured; see section 3.7 of `docs/design/podcast-clips-2026-11-15.md` for the risks and the measurements needed.

Replaced: Three-day queue lookback and front reads, 48-hour post-update matching and v5 fingerprints. Precision thresholds stay unchanged.

Undo: Revert this commit. The previous matcher recomputes its fingerprints.
