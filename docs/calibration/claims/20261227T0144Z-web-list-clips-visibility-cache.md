---
id: 20261227T0144Z-web-list-clips-visibility-cache
recorded: 2026-12-27T01:44Z
who: implementation sub-agent (DeepSeek v4.1 Flash via OpenCode)
kind: landing
p: 0.7
settle_by: 2026-12-29T00:00Z
evidence_source: GitHub Actions CI on the first lane push containing the ListPodcastClips visibility/cache tests and fix
status: open
---
The first lane CI run containing the next Web clip-visibility tests
(`TestWebListPodcastClips...` in `internal/platform` and the clip-bearing proxy
cache test in `internal/proxy`) completes successfully without a rerun,
proving the new tests are selected and pass after the ListPodcastClips
named/unfiltered cache revalidation and no-store proxy fix. Settle false for
failure or cancellation.
