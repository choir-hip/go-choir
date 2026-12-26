# Podcast passage hints hydrate every 30-day story on every request

Date: 2026-12-26. Status: fix written, not yet run by CI or deployed.

## Problem

`PodcastPassageHints` (`internal/platform/podcast_hints.go`) takes at most 25
story routes, but calls `recentPodcastStories` over 30 days, which builds every
front story (version edges, version, manifest, hero and sometimes a blob), and
then keeps only the requested ones. One unreadable story anywhere in the window
also fails a request that did not name it.

## Evidence

Read from code, not measured. The front request is up to 2,000 stories over 20
pages (Slice 7a), so at 25 routes a request one pass is up to 80 requests.

## Belief

`recentPodcastStoriesFor` already takes the wanted routes and builds only
those rows. `PutPodcastClips` uses it. Passing the request's route set gives
the same answer for the requested routes.

Calculated, not measured: with 2,000 stories and each requested once, story
builds per pass fall from up to 160,000 (80 x 2,000) to up to 2,000.

## Remaining error

- Each request still reads and decodes publication metadata rows, up to
  `podcastRecentFrontScanMax` (5,000). A route that is not on the front makes
  its request read the whole window. Calculated only; no timing taken.
- A requested story that is unreadable still fails its request.
- The full walk has other callers, not looked at here.
