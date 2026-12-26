---
id: 20261226T0740Z-podcast-slice5-programme-and-catalog-2k
recorded: 2026-12-26T07:40Z
who: podcast slice 5 implementation sub-agent (Gemini Helium)
kind: performance
p: 0.72
settle_by: 2026-12-29T07:40Z
evidence_source: staging/node-b catalog feed count, GET /api/platform/podcast-clips?limit=300 distinct-show count, and playability check over the first 24 hours after Slice 5 deploys
status: open
---
In the first 24 hours after Podcast Slice 5 deploys and workers complete a polling cycle on `config/podcast-feeds.json` (2,051 entries), all three hold:
1. the live catalog serves `>= 2,000` active feeds;
2. `GET /api/platform/podcast-clips?limit=300` returns clips from `>= 100` distinct shows;
3. `>= 98%` of returned top-300 clips are playable (valid http(s) audio enclosure URL and relocatable v1 fingerprint).

False if any of the three fails; lapsed if Slice 5 does not deploy by the settle time.
