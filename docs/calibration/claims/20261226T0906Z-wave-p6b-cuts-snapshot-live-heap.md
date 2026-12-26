---
id: 20261226T0906Z-wave-p6b-cuts-snapshot-live-heap
recorded: 2026-12-26T09:06Z
who: Gemini Helium implementation sub-agent (Wave P6b)
kind: performance
p: 0.65
settle_by: 2026-12-30T18:00Z
evidence_source: live Paper boot+40m heap pprof after deploying Wave P6b, summing cumulative inuse_space under (*SnapshotCache).runLoad ((*Store).loadSnapshot) plus (*SnapshotCache).ApplyObjects excluding copyHeld against boot48-bc4910275-heap.pb.gz
status: open
---
After Wave P6b is deployed to the live Paper, a `boot+40m` heap profile shows
combined cumulative `inuse_space` under `(*SnapshotCache).runLoad`
(`(*Store).loadSnapshot`, `490.33 MB` in `boot48-bc4910275-heap.pb.gz`) plus
`(*SnapshotCache).ApplyObjects` excluding `copyHeld` (`8.50 MB` in
`boot48-bc4910275-heap.pb.gz`, total baseline `498.83 MB`) is at most
`399.0 MB` (a cut of at least `20%`). Summing from `runLoad` and
`ApplyObjects` (minus `copyHeld`) captures all retained strings, slices, maps,
structs, and `citationKey` strings regardless of internal frame renames
(`decodeAndApplySnapshotObject`, `strings.Clone`, `compactStrings`,
`compactMetadata`). Note `citationKey`'s `39.51 MB` map-key retention does not
shrink (it keeps the same `"%d:%s->%s"` key bytes while removing `fmt.Sprintf`
CPU overhead), and `reflect.growslice` was already counted inside `loadSnapshot`
rather than additive. The claim is judged on that profile as read.
