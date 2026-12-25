---
date: 2026-12-25
title: emergent beat detection stops allocating per event and newsroom reads share snapshots
class: orange
---
What: `detectEmergentBeatsIndexed` now scans offbeat events into compact
24-byte item descriptors and flat arenas (outlets interned to integer IDs),
orders one sparse occurrence array instead of per-anchor posting slices, and
reuses cluster scratch; `DetectEmergentBeats` builds a minimal index for only
the fields it reads; the newsroom Law L9 outlet walk shares publisher/private
caches and skips caching leaf events. Read-only newsroom callers use
`SharedSnapshot` instead of cloning the scope.

Why: a live Paper `alloc_space` profile at 2026-12-25T06:50Z put
`worldmachine.DetectEmergentBeats` at 39.81 GB (27.71% of all allocations in
11 minutes), concentrated in `addItem`/`normalizeIDs`/per-event maps and
`entityItems` slices. Record:
[the problem](../problems/paper-emergent-beat-detect-allocates-39gb-2026-12-25.md).

Proof: not proved live. `TestDetectEmergentBeatsIndexedMatchesReference` compares
the detector with a frozen reference on a 355-event multi-beat, multi-outlet,
surprise-cast, collision, owner-private, Choir-self-citation fixture, and
`TestEmergentOutletsWalkMatchesLawL9Index` / `TestOwnerPrivateSourceFastHelperMatches`
pin the walk and privacy helper. `go test -benchmem` (20x, three runs):
`BenchmarkDetectEmergentBeatsIndexed` 686,693 to 65,996 B/op and 8,932 to 283
allocs/op (10.40x B/op); frozen reference benchmark 689,554 to 65,996 B/op
(10.45x); full public `BenchmarkDetectEmergentBeats` 1,006,556 to 121,224
B/op and 10,270 to 746 allocs/op. Race allocation budget test passes at
65,936 B / 281 allocs.

Replaced: per-event `normalizeIDs` maps/slices, per-event `ents`/outlet
slices, `outcomeEventViewIndexed` (only SourceIDs were read), per-anchor
`map[string][]int` posting slices, the full newsroom index on the sweep path,
and full snapshot clones for read-only newsroom lookups (promotion paths keep
an owned clone).

Undo: revert the commit.
