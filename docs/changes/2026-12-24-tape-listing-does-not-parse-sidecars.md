---
date: 2026-12-24
title: a tape lookup no longer parses every cold-tier sidecar
class: red
---
What: the tape reader's directory listing takes a segment as tiered from its
sidecar's file name. The contents are read when a reader first opens the tiered
segment (`openSealed`), or before its first fetch if the segment was still local
then. When the listing shows neither the segment
nor its sidecar, the paths still decide, as before.

What a damaged sidecar does now:
- In a reader that has not opened that segment, a lookup that reaches it is
  `ErrCorrupt`, and so is one that finds nothing. An object in a newer, intact
  segment is served; before, one damaged sidecar failed every segment read of
  that computer.
- In a reader that already opened the segment, a miss is answered as absent. That
  is true, because the validated index proves it, but the damage is reported
  later than before. A hit uses the sidecar validated earlier, and the fetched
  segment is still checked against that SHA-256; if none was validated it is
  `ErrCorrupt`.
- `Appender` no longer refuses to append because of an older segment's sidecar;
  it still validates the last segment. `HasSegments` and `SealedSegments` list the
  segment. `Scan` fails when it reaches it, after the records before it.

Why: `docs/problems/corpusd-parses-every-tiered-sidecar-on-every-tape-lookup-2026-12-24.md`.

Proof: `internal/tapestore/listing_test.go`; the parse and damaged-sidecar
tests fail on the old code. `BenchmarkListTiered`, at the Paper's 3,016
segments: 117 ms and 89,419 allocations before, 5 ms and 15,166 after. Not yet
proved on staging: claim `20261224T0642Z-corpusd-tape-listing-under-a-tenth-of-a-core`.

Replaced: `readTieredSidecar` in `listNames`, and the formatted-name compare in
`parseSegName`.

Undo: revert. Nothing on disk changes.
