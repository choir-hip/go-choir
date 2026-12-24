---
date: 2026-12-24
title: a tape lookup no longer parses every cold-tier sidecar
class: red
---
What: the tape reader's directory listing takes a segment as tiered from its
sidecar's file name. The contents are read once, by `openSealed`, before a
lookup first trusts that segment. When the listing shows neither the segment
nor its sidecar, the paths still decide, as before.

What a damaged sidecar does now: a lookup that reaches its segment is still
`ErrCorrupt`, and so is a lookup that finds nothing, so damage never reads as
an absence. An object in a newer, intact segment is now served; before, one
damaged sidecar failed every segment read of that computer.
A process that had already validated a sidecar keeps using what it read, and
the segment it fetches is still checked against that SHA-256.

Why: `docs/problems/corpusd-parses-every-tiered-sidecar-on-every-tape-lookup-2026-12-24.md`.

Proof: `internal/tapestore/listing_test.go`; the parse and damaged-sidecar
tests fail on the old code. `BenchmarkListTiered`, at the Paper's 3,016
segments: 117 ms and 89,419 allocations before, 5 ms and 15,166 after. Not yet
proved on staging: claim `20261224T0642Z-corpusd-tape-listing-under-a-tenth-of-a-core`.

Replaced: `readTieredSidecar` in `listNames`, and the formatted-name compare in
`parseSegName`.

Undo: revert. Nothing on disk changes.
