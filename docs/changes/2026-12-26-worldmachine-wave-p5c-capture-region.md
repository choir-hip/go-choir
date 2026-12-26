---
date: 2026-12-26
title: World-machine capture ingest reads cached postings, sources and target text (Wave P5c)
class: orange
---
What: Capture ingest now reads derived views that the snapshot cache keeps across writes, and writers let go of their snapshot before they write.
- The source index by entity is extended with each pure addition of a source or backing, as a new immutable layer. A replacement or tombstone rebuilds it on next use.
- A new capture region (`capture_views.go`) holds the collision-target postings by entity and tag, and one slot per target for its geometry, summary text and tokens, filled on first use. A capture batch layers only its own staged values over it.
- `rankNeighborhood` keeps only the best `Limit` hits and builds items for those. `differenceIDs` and `localRegion` allocate less.
- Release before commit: the beat lifecycle sweep runs its three detectors and lets go before its first write; `PromoteEmergentBeat` verifies the proposal, copies the few stored desk entities it needs and lets go (it no longer copies the whole entity map); the two conflict fallbacks (capture batch, texture score batch) read what they need from a fresh snapshot, let go, then write.
- A source staged for an already committed backing now reaches the forecast witness check.

Why: On live Paper `bc49102755fe` at `boot+49m`, `stageCaptureIngest` had allocated `19.70 GB` of `116.44 GB` (`16.92%`), of which `buildPostings` `2.50 GB`, the source index rebuild `3.41 GB` and re-reading target text `5.78 GB`; `ApplyObjects` map copies for held snapshots were another `19.63 GB`.

Proof: not proved live. Locally: `go test -race ./internal/worldmachine/...` passes, including `wave_p5c_test.go` (cached against full-scan parity across writes, older snapshots keeping their views, staged values staying out of the shared cache, concurrent readers and writers, and no map copy by the four writers above) and the unchanged ingest golden file. Claim: `20261226T0742Z-wave-p5c-cuts-capture-ingest-allocs`.

`go test -run='^$' -bench=BenchmarkWaveP5c -benchmem -benchtime=60x ./internal/worldmachine` on Apple M1, 44,000 events and 40,000 sources, one warm-up batch:

| Captures per batch | Before ns/op | After ns/op | Before B/op | After B/op | Before allocs/op | After allocs/op |
| ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 1 | 179,539,556 | 5,294,012 | 17,626,362 | 1,375,173 | 116,787 | 9,318 |
| 8 | 205,010,265 | 28,690,763 | 57,025,579 | 5,859,209 | 226,628 | 65,727 |
| 40 | 291,132,694 | 160,129,678 | 116,502,258 | 27,730,916 | 494,881 | 324,799 |

The capture batch copied no map before or after in this benchmark, which has no concurrent reader. The live map copies come from writes while someone else holds the snapshot; this change removes four such holders inside the world machine, not the readers.

Cost: the region is retained memory. At 24,000 collision targets it measured `4.9 MB` of postings and slots, plus up to `19.7 MB` of geometry and target text if every target has been read, about `1 KB` a target.

Left: `internal/agentcore/wm_newsroom.go` still holds a promotion snapshot across `PromoteEmergentBeatsWithSnapshot`'s writes (outside this change's files). A second consecutive conflict in the capture batch still writes while holding its snapshot.

Replaced: the per-batch `buildPostings` scan, the per-write rebuild of the source index, and per-batch re-tokenizing of neighbour summaries. A snapshot with no cache takes the old paths.

Undo: revert this commit (no schema, stored-format or guest-security-surface change).
