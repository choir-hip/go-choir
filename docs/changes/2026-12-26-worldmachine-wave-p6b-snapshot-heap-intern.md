---
date: 2026-12-26
title: World-machine snapshot string interning, slice compaction, and citationKey fast path (Wave P6b)
class: orange
---
What: Added load-scoped and write-through string interning, slice/empty-map compaction, pre-sized snapshot maps, and an allocation-minimal `citationKey` formatter inside `internal/worldmachine`:
- New `internal/worldmachine/snapshot_intern.go`:
  - Compile-time constant canonicalization for enums (`EntityKind`, `Stroke`, `Tense`, `BackingKind`, `InterventionMode`, `CollisionRelation`, `ScoreDirection`, `SettlementVerdict`), `Citation.Kind` (including `collision_*`), `ClaimSpec.TargetKind`, well-known desk/system/corpus entity IDs, topic tags, provenance labels, and metadata keys/common values.
  - Load-scoped (and multi-object `ApplyObjects` batch-scoped) `stringInterner` (`map[string]string` with `strings.Clone` on miss so no backing buffer can be pinned) deduplicating cross-referenced IDs (`Entity.ID`, `ParentEntityID`, `Source.ID`, `Mentions`, `Event.Envelope.ID`, `JoinedEntities`, `SupersedesEventID`, `ParentLessonIDs`, `Lesson.ScopeDeskID`, `TargetEntities`, `RetractsLessonID`, `Score.ForecastEventID`, `ScorerEntityID`, `SubjectEntityID`, `Collision.CaptureSourceID`, `TargetEventID`, `Backing.SourceID`, `EventID`, `AttachedBy`, `Citation.FromEventID`, `ToEventID`, `AuthorEntityID`, `HorizonSettlement.ForecastEventID`, `WitnessSourceID`, `WitnessEventID`), `OriginPublisher`, `SourceDeskID`, `TopicTags`, `ProvenanceLabels`, `Distribution` keys, and `Metadata` keys + short values (`<= 128` bytes).
  - Exact-capacity slice compaction (`compactStrings`, `compactFloat64s`) copying whenever `cap(s) > len(s)` (releasing over-allocated `reflect.growslice` backing arrays, which `slices.Clip` alone keeps alive) and normalizing empty slices to `nil`.
  - Empty non-nil `Metadata` and `ClaimSpec.Distribution` maps compacted to `nil`; non-empty maps rebuilt at exact capacity with canonical keys.
  - `loadSnapshot` pre-counts live objects per kind to pre-size maps and decodes via typed helpers (`decodeAndApplySnapshotObject`) without per-object closures.
  - `SnapshotCache.ApplyObjects` and pending replay call `op.reuse` under `c.mu.Lock()` before applying/indexing so newly written objects reuse existing snapshot string headers without mutating any held snapshot.
- `citationKey` in `types.go` replaces `fmt.Sprintf("%d:%s->%s", len(fromID), fromID, toID)` with `strconv.AppendInt` and a stack `[256]byte` buffer (preserving the exact `"%d:%s->%s"` format used for map keys and persisted citation canonical IDs).

Why: On live Paper `bc49102755fe` at `boot+49m` (`boot48-bc4910275-heap.pb.gz`, `1,108.97 MB` live `inuse_space`), cumulative `inuse_space` under `(*SnapshotCache).runLoad` (`(*Store).loadSnapshot`, `490.33 MB`) plus `(*SnapshotCache).ApplyObjects` excluding `copyHeld` (`8.50 MB`) totaled `498.83 MB` (`44.98%`, with `decodeSnapshotOp` -> `encoding/json.Unmarshal` -> `literalStore` holding `457.32 MB` and `citationKey` holding `39.51 MB` inside that total; `reflect.growslice` at `73.28 MB` was also part of load decoding rather than additive).

Proof: not proved live. Locally: `direnv exec /Users/wiz/Dev/go-choir go test -count=1 -race ./internal/worldmachine/...` passes (`internal/worldmachine` 88.719s, `internal/worldmachine/laneci` 1.519s). `wave_p6b_test.go` verifies exact `citationKey` format, cross-object/load-order string sharing, no `obj.Body` buffer retention, slice/map compaction, `ApplyObjects` and pending-replay string reuse under `-race`, and full view parity. Claim: `20261226T0906Z-wave-p6b-cuts-snapshot-live-heap`.

Synthetic Paper-scale measurement (40k events, 80k citations, 40k sources, 40k backings, 10k settlements, 5k entities, Apple M1):
- Live `runtime.MemStats.HeapAlloc` after GC (`TestWaveP6bSnapshotHeapReduction`): `151.51 MB` before -> `100.08 MB` after (**`51.44 MB` saved, `33.9%`**).
- `BenchmarkWaveP6bLoadSnapshot`: `944.19 ms/op`, `311.09 MB/op`, `5.60M allocs/op` baseline -> `1,034.23 ms/op`, `397.22 MB/op`, `5.93M allocs/op` after (transient load-time allocs freed when `loadSnapshot` returns).
- `BenchmarkWaveP6bCitationKey`: `179.2 ns/op` (97–136 ns/op in review rerun), `80 B/op`, `1 allocs/op` baseline (`fmt.Sprintf`) -> `33.97 ns/op`, `80 B/op`, `1 allocs/op` after (same map-key retention; removes `fmt.Sprintf` CPU overhead).

Replaced: un-interned `json.Unmarshal` decoding in `decodeSnapshotOp` / `loadSnapshot` and `fmt.Sprintf` in `citationKey`.

Undo: revert this commit (no schema, stored-format, or guest-security-surface change).
