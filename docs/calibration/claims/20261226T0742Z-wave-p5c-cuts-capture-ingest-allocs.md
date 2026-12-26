---
id: 20261226T0742Z-wave-p5c-cuts-capture-ingest-allocs
recorded: 2026-12-26T07:42Z
who: Claude Sonnet 5.6 implementation sub-agent (Wave P5c)
kind: performance
p: 0.6
settle_by: 2026-12-30T18:00Z
evidence_source: live Paper boot+40m heap pprof after deploying Wave P5c, reading stageCaptureIngest cumulative alloc_space against boot48-bc4910275-heap.pb.gz
status: open
---
After Wave P5c is deployed to the live Paper, a `boot+40m` heap profile shows
`stageCaptureIngest` cumulative `alloc_space` of at most `6.57 GB`, at least 3x
below the `19.70 GB` in `boot48-bc4910275-heap.pb.gz` (taken at `boot+49m`).
The claim is judged on that number as read, whatever the capture traffic of the
window.
