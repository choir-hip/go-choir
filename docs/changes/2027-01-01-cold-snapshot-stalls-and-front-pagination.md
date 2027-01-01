---
date: 2027-01-01
title: Keep Paper routing and Texture turns moving during WorldMachine warmup
class: orange
---
What: Story registration follows parent IDs after releasing the router lock.
Optional frame, child and beat reads wait up to 250 ms for the shared scan.
Prominence uses explicit topics or cited sources and checks prior forecasts
by author on a cold cache. Front gets a single-cell pagination example.

Why: [Paper lost 14.5 minutes after boot and Front spent up to 64 turns paging](../problems/post-boot-cold-snapshot-stalls-and-front-pagination-2027-01-01.md).

Proof: Built locally, not yet proved on staging. Regression tests cover the
lock, cold reads, warm enrichment, supersession and Front guidance. The
cold forecast query still inspects event headers. Live latency and model
turn counts remain to be measured.

Replaced: Full-scope waits for registration, enrichment and prominence,
plus an example that fetched one page.

Undo: Revert this change. No schema or protocol change.
