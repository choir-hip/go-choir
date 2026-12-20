---
id: 20261220T0450Z-shows-youtube-liked-latest-search-and-video-kind
recorded: 2026-12-20T04:50Z
who: Gemini 4 Neon (lead)
kind: landing
p: 0.80
settle_by: 2026-12-21T04:50Z
evidence_source: CI run + staging deploy + live authenticated staging/device checks of playlists (LL), /latest, /search, and runsheet KindVideo
status: open
---
Deploying Slice 1d (`Liked videos` prepended on page 1 of `/api/platform/youtube/playlists`,
`/api/platform/youtube/latest` subscription uploads feed, `/api/platform/youtube/search`, and
`runsheet.KindVideo`) passes full CI for every required job, deploys live to `https://choir.news`
matching the pushed commit header, and serves live `Liked videos`, `/latest`, and `/search` with
`Cache-Control: no-store, private` without regressing disconnect purge or day-30 cache expiry.
