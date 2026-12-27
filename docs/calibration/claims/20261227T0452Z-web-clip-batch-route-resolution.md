---
id: 20261227T0452Z-web-clip-batch-route-resolution
recorded: 2026-12-27T04:52Z
who: implementation sub-agent (DeepSeek v4.1 Flash via OpenCode)
kind: landing
p: 0.7
settle_by: 2026-12-29T00:00Z
evidence_source: GitHub Actions CI on the first lane push containing the batch route resolution tests and TestWebListPodcastClipsWarmCostDiagnostic
status: open
---
The first lane CI run containing the batch route resolution tests and the
warm-cost diagnostic completes green without rerun. In its CLIPWARMDIAG lines
for the identical 300x1 and 50x6 cohorts, route resolution uses at most 4
statements (lookup_key_seek + route_batch, or JSON-scan route_batch) and total
statements are at most 16 in both shapes, compared with the pre-fix 605 and 105;
the tests for ordering, malformed/missing/withdrawn/merged routes, ambiguous
duplicates, lookup errors, SQL bounds, coalesced reads and HTTP controls pass.
Settle false if the test fails, is cancelled, or any shape exceeds its bound.
