---
date: 2026-12-30
title: Read object bodies in rowid order inside the original snapshot
class: orange
---

Why: The [Paper trace](../problems/paper-refresh-wal-checkpoint-exceeds-deploy-probe-timeout-2026-12-25.md#world-machine-scope-deadlines-december-30-utc)
shows recurring load timeouts.

Replaced: Batching the surviving headers in caller order.

What: The reader sorts integer key and destination pairs,
fetches the same batches of at most 256 keys in increasing key order and
verifies each returned key before placing the body at its original position.
No schema, write, authority, deadline or transaction boundary changes.
Applies to filtered snapshots, trajectory reads and filtered owner lists.

Proof: Local verification used uncached objectgraph and worldmachine tests, objectgraph
vet and focused race tests including rowid query plans, NULL, missing
and duplicate bodies, ordering across batches and cancellation.

BenchmarkBodyLocality reads 32,768 scrambled keys with about 1,500 bytes
per body on a disposable SQLite file. The first two-iteration comparison
gave medians 268 and 232 ms. A three-iteration comparison with other
builds active went the other way, 297 and 360 ms. With both test binaries
prebuilt against the same fixture, one Go CPU, alternating order and four
reads per sample, times in ms were as follows.

| Variant | Samples | Median |
| --- | --- | ---: |
| 7327039d48 | 281, 434, 361, 267, 225, 232 | 274 |
| Ordered | 305, 162, 305, 180, 222, 167 | 201 |

Host load varied. These samples establish neither a reliable speedup on
Paper nor relief of its WAL. After deployment compare scope deadlines,
successful loads, publication health and allocated log bytes.

Undo: Revert the change if reader costs or health regress. No migration to undo.

Review follow-up preserves the fetch-bodies diagnostic prefix on early
cancellation. Plans for 1, 3, 255 and 256 keys used rowid seeks without
a temporary sort. After a writer deleted and reused key 257 in a single
commit, the original read transaction returned the old body in its last
batch while the writer saw the new body. The uncached objectgraph and
worldmachine suites, focused race suite and objectgraph vet passed.
Duplicate header keys still return ErrMissingBody for compatibility.
If multiple rows are missing the first reported one follows lookup order.
