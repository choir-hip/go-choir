---
date: 2026-12-25
title: World machine stops copying the scope and repeating outlet lists
class: orange
---
What: Four allocation sites are reshaped, with the same output.
(1) Emergent-beat detection keeps each distinct outlet set once, interned as
whichever is smaller (sorted IDs or a bitset), instead of one outlet list per
offbeat item.
(2) Snapshot readers take `AcquireSharedSnapshot` and release it. A write then
changes a map in place unless someone still holds it, and copies only the held
maps. Batch capture ingest and Texture score writes stage over a small overlay
instead of cloning every map; a score batch that conflicts reloads once, writes
nothing if that reload fails, and stages what it then writes. Read-only callers
release, most of them before they write. Some keep the snapshot across their
writes on purpose (`RunBeatLifecycleSweep` in `beatgraph.go`, the post-settle
pass in `laneci/forecast.go`), so those writes still copy the held maps.
`SharedSnapshot` stays, for good-held reads.
(3) Surprise routing looks up only the sources a scoped cast names, and builds
only the routing parts of the newsroom index, only when a candidate is
surprising. The lesson source index is still built lazily by walking every
backing, keeping the entities lessons join, so a scoped cast can visit them all.
(4) Event geometry reuses an already sorted entity list. A full-scan
neighbourhood no longer caches every event it visits; the neighbours it selects
are still cached.

Why: the live Paper at `90b9c5e94a79` allocated 87.66 GB in 17 minutes and
peaked at 3.94 GiB
([problem record](../problems/worldmachine-emergent-outlet-arena-and-cow-allocs-2026-12-25.md)).

Proof: not proved on the Paper. Local `-race` tests of `worldmachine`, `laneci`
and the world-machine tests of `agentcore` pass, with parity tests against frozen
copies of the old routing, geometry and detection. A regression test injects a
conflict and then a failed reload into a 3-score batch, cached and uncached: no
score is persisted, the reload happens once, and the 3 staged events return with
the error. Detection allocations per run (Apple M1, `-benchmem`), base
`ee203c088` to this change: 8 hubs of 300 outlets, 70.5 MB to 25.6 MB; 16,384
distinct publishers (singleton sets), 26.9 MB to 30.1 MB. Dense bitsets alone,
reviewed and dropped, took 131 MB on the second. Live proof is the claim
`20261225T1230Z-wave-p3-halves-worldmachine-allocs-and-rss`.

Replaced: flat per-item outlet ID arena; a copy of each touched map after any
shared read; whole-scope clones for batch writes; full index builds for scoped
surprise casts.

Undo: revert the commit. No stored format changes.
