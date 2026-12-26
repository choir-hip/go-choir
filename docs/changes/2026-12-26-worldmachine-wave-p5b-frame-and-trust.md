---
date: 2026-12-26
title: World-machine derived caches for StoryRelatedAndPredictions, CaptureCompressionTrust, SourceTrust and WorldModelLessons (Wave P5b-WM)
class: orange
---
What: Added five lazy, immutable sub-caches on `snapshotDerived` (widened `derivedInv` from `uint8` to `uint16`), all guarded by `derivedFor()` owner-pointer equality so shallow struct copies (`out := *snap`) never read or poison a base cache:
- `backings` (`invBackings`, invalidated when `mapBackings` is touched): pre-sorted `map[string][]string` replacing repeated `buildBackingsByEvent` scans and `sourceGeometry` clone+sort passes.
- `superseded` (`invSuperseded`, invalidated on `mapSupersessions` or events with `SupersedesEventID != ""`): caches `buildSupersededMap(snap)` for `SourceTrust` because `buildSupersededMap` includes any key in `snap.Supersessions` and any `ev.Envelope.SupersedesEventID` even where `supersederOf` returns `""`.
- `lessons` (`invLessons`, invalidated on `StrokeLesson` events): caches the sorted slice of `StrokeLesson` events so `WorldModelLessons` runs in `O(lessons)` (and evaluates active lessons through `checkForecastIndexed` over the cached `sourceIndex`).
- `captureTrust` (`invScores | invCaptureTrust | invSuperseded`, invalidated on score changes, `desk:capture` event writes, supersession writes, or settlements targeting `desk:capture` or unknown events): caches corpus-level `CaptureCompressionTrust(snap, CorpusEntityID)` and returns a fresh shallow copy of `CollisionCounts` so callers cannot mutate the cache. `computeCaptureCompressionTrust` also switched `compressionEvents` from `map[string]Event` to `map[string]struct{}`.
- `frame` (`invFrame`, invalidated on `mapSources`/`mapBackings`/`mapCitations`, event writes affecting story-doc keys or topical candidates, or events listed in `lateFromIDs` — all `CiteTranscludes`/`CiteDefault`/`CitePrediction` citing IDs including dangling and owner-private ones): caches `byStoryDoc`, `byTopicalEntity`, `lateCitedBy`, and `lateFromIDs`. `StoryRelatedAndPredictions` uses `frame`, `backings`, skips non-revision/non-forecast candidates before geometry/intersection work, and evaluates unsettled prominence forecasts through `prominenceCheckFromSourceIndex` over Wave P4b's cached `sourceIndex` instead of allocating `newProminenceSourceIndex`.

Why: On live Paper `78e4cb7440e7` at `boot+46m`, `StoryRelatedAndPredictions` (`22.67%` CPU `1.02s/4.50s` + `2.84 GB` allocs), `CaptureCompressionTrust`/`SourceTrust` (`9.11%` CPU `0.41s/4.50s` + `4.59 GB` allocs), and `WorldModelLessons` (`5.11%` CPU `0.23s/4.50s`) accounted for `34.44%` of all live Paper VM CPU and `7.47 GB` allocs/46m.

Proof: not proved live. Locally: `go vet ./internal/worldmachine/...` and `go test -race ./internal/worldmachine/...` pass (including `wave_p5b_test.go` covering cached-vs-uncached parity, privacy/dedup, mismatched `Supersessions` / event-only `SupersedesEventID`, `CollisionCounts` non-aliasing, shallow-copy isolation, `ApplyObjects` mutation/invalidation parity across all kinds, invalidation precision, and concurrent reader/writer stress).

Benchmarks on Apple M1 (`go test -run=^$ -bench=BenchmarkWaveP5b -benchmem -benchtime=500ms ./internal/worldmachine`, 4,000-event held Paper-shaped snapshot: 1,600 backed sources, 600 capture compression/collision events, 400 `desk:capture` forecasts, 400 prominence forecasts, 400 story revisions, 580 scores, 20 lessons):

| Benchmark | Before `ns/op` | After `ns/op` | Speedup | Before `B/op` | After `B/op` | Before `allocs/op` | After `allocs/op` |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| `StoryRelatedAndPredictions` | 8,363,173 | 855,311 | 9.8x | 924,535 | 152,855 | 8,344 | 2,038 |
| `CaptureCompressionTrust` | 2,321,993 | 432.3 | 5,371x | 238,579 | 256 | 650 | 2 |
| `SourceTrust` | 952,738 | 698,344 | 1.4x | 55,000 | 51,456 | 21 | 17 |
| `WorldModelLessons` | 9,648,714 | 32,077 | 301x | 32,840 | 32,256 | 9 | 6 |

Replaced: Per-call `newProminenceSourceIndex`, `buildBackingsByEvent`, `neighborhoodFiltered` O(N) scans, `CitedBy` citation scans, `compressionEvents` `map[string]Event` copies, per-call `buildSupersededMap` in `SourceTrust`, and double O(N) `snap.Events` scans in `WorldModelLessons`. Uncached snapshots (`derived == nil`) retain exact fallback behavior.

Undo: revert this commit (no schema, stored-format, or guest-security-surface changes).
