---
date: 2026-12-26
title: podcast passage hints build only the requested stories
class: orange
---
What: `PodcastPassageHints` passes its requested routes to
`recentPodcastStoriesFor`, so it builds those stories and not every front story
of the last 30 days. An unreadable story it did not ask for no longer fails it.

Why: each request names at most 25 routes and a pass over 2,000 stories is up
to 80 requests, each building every story. Illustrative calculation, not measured and not a
maximum: with 2,000 eligible stories and 80 successful requests, 160,000 story
builds a pass fall to 2,000. Each request still scans publication metadata rows,
up to 5,000 per request (`podcastRecentFrontScanMax`).

Proof: not proved. `podcast_hints_scope_test.go` was written first and neither
it nor the package suite has been run; lane CI is to run them. No timing and no
deployed proof.

Replaced: a full `recentPodcastStories` walk filtered to the requested routes.
That full walk now has only test callers.

Undo: revert the commit.
