# Paper emergent-beat detection allocates 39.81 GB in 11 minutes (2026-12-25)

Status: fixed in the change that adds this file; not proved live yet.
Mutation class: orange.

## Problem

A live Paper `alloc_space` profile (2026-12-25T06:50Z, 11 minutes after boot
on `066591769`, total 140.30 GB allocated) puts
`worldmachine.DetectEmergentBeats` at 39.81 GB, 27.71% of all allocations:

- `detectEmergentBeatsIndexed.func1` (the `addItem` closure): 22.44 GB,
  15.62%.
- `detectEmergentBeatsIndexed` flat: 10.45 GB, 7.27%.
- `detectEmergentBeatsIndexed.func2` -> `normalizeIDs`: 6.69 GB, 4.66%.

## Cause

`detectEmergentBeatsIndexed` runs from the five-minute horizon sweep
(`sweepAllEmergentBeats` -> `DetectAndPromoteEmergentBeats`) and from every
`NewsroomTreeSnapshot`. Per offbeat event it allocated fresh maps and slices:

- `addItem` called `normalizeIDs` on entities, source IDs and outlets: each
  call allocated a new `seen` map and output slice, plus a growing `unowned`
  slice and a geometrically growing `items` slice. Case 3 also built a full
  `OutcomeView` (source copies, mention set and entity slice) only to use its
  `SourceIDs`.
- Case 1 and Case 2 allocated a fresh outlet map and outlet list per event;
  all three cases copied joined entities into a new `ents` slice only to
  normalize and discard it.
- Pass 1 stored `entityItems map[string][]int`, allocating one growing backing
  slice per anchor entity.
- `DetectEmergentBeats` built the full `buildNewsroomIndex` (scores, lessons,
  stories, settlements, lifecycle graph) although the detector reads only
  owned beat topics, beat cluster keys and the Law L9 backing/citation maps.
- The unexported per-index `underlyingOutlets` wrapper cached full
  `OutletCorroboration` records (including `VisitedEvents`) and called
  `sanitizeExternalPublisher` per source event even though a scope has few
  publishers and most offbeat events are leaf events with no outgoing cites.

## Change

- `detectEmergentBeatsIndexed` scans each event into compact 24-byte item
  descriptors and flat entity/source/outlet arenas (outlets interned to small
  integer IDs), sorts one occurrence order array instead of per-anchor posting
  slices, and evaluates clusters with reusable slices and generation-marked
  outlet IDs. It keeps exact normalization, dedupe, ordering, parent-beat
  routing, owner-private rejection and Law L9 semantics.
- `DetectEmergentBeats` uses a minimal index (`buildEmergentBeatsIndex`) for
  only the fields the detector reads.
- `underlyingOutlets` in `newsroom.go` uses reusable walk scratch, a lean cache
  for cited events, shared publisher singletons for leaf events and memoized
  publisher sanitization. `isOwnerPrivateSourceForIndex` matches
  `IsOwnerPrivateSource` without `strings.Split` per source.
- Read-only newsroom callers use `SharedSnapshot`: 
  `RegisterNewsroomStory` (both lookups), `RecordParentGroundForecast` (both
  lookups), `HasActiveParentGroundForecast`, `CastSurpriseDown`,
  `CastSurprisesForSources` (when `snap == nil`), `RecordFrontTeachingScore`,
  agentcore's `wmOpenedStoryBeatAndLabel`, `ensureNewsroomGroundForecasts` and
  `WorldMachineNewsroomTree`. `PromoteEmergentBeat` and
  `DetectAndPromoteEmergentBeats` keep `Snapshot` because promotion mutates
  `snap.Entities` through `registerNewsroomBeatWithSnapshot`.

## Proof

Local only so far (not proved live):

- Frozen-reference equivalence on a 355-event realistic graph with beats,
  sub-beats, multi-outlet clusters, surprise casts, collisions, owner-private
  transitive provenance, Choir self-citation chains, existing beat/slug
  collisions and dense single-outlet noise: `TestDetectEmergentBeatsIndexedMatchesReference`
  passes for all thresholds and the public entry point.
- `TestEmergentOutletsWalkMatchesLawL9Index` compares the lean walk with
  `newLawL9Index` over every fixture event; `TestOwnerPrivateSourceFastHelperMatches`
  matches metadata variants.
- `go test -benchmem` on the fixture (20x, three runs):
  - `BenchmarkDetectEmergentBeatsIndexed`: 686,693 B/op / 8,932 allocs/op
    before; 65,996 B/op / 283 allocs/op after (10.40x B/op, 31.6x allocs/op;
    frozen reference benchmark: 689,554 B/op / 9,042 allocs/op, 10.45x B/op).
  - `BenchmarkDetectEmergentBeats` (full entry point): 1,006,556 B/op /
    10,270 allocs/op before; 121,224 B/op / 746 allocs/op after (8.3x B/op,
    13.8x allocs/op).
- `TestDetectEmergentBeatsAllocationBudget` bounds a cold call to 96 KiB and
  500 allocs; race run passes at 65,936 B / 281 allocs.

## Remaining error

- Not proved on staging or the live Paper; a post-deploy live `alloc_space`
  profile is needed to confirm the 39.81 GB bucket disappears.
- `buildNewsroomIndex` still allocates the full score/lesson/tree index for
  `NewsroomTreeSnapshot`; its `latestValidatedScores` helper lives in
  `scoring.go` outside this lane's file boundary. The sweep path now uses the
  minimal index.
- The calibration claim recorded with this change is
  `20261225T0717Z-emergent-beat-detect-allocations`.
