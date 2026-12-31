# ResolveSubbeat repeats the scoped routing scan for every event

Standing: governing | kind: happened | settled-by: deployed Paper Capture Router timings and scoped cache regression tests

The December 31 Paper trace supplied for this investigation shows 15 events
taking 6m36.455s and 10 taking 6m7.058s. The funnel recorded 6,620,981 ms
of guard wait, 151 two-outlet candidates, three Texture starts and one distinct
publication.

ResolveSubbeat calls LoadBeatRouting for each event. The scoped SQL still
checks JSON headers across entities and events on an 80 GiB database. Each
call also rebuilds the same routing index. This is a plausible contributor
to guard contention. The pass totals do not isolate SQL time.

Failure list before implementation

- Repeated or concurrent lookups and separate store handles repeat the scan.
- One caller leaving can cancel the shared read. Failed reads can poison it.
- A desk, Front outcome, Beat outcome or forecast, deletion or undecodable
  routing object can leave stale results even when no full snapshot exists.
- A load overlapping a commit or reset can publish obsolete routes.
- Review found that the cold scan selects routing or malformed headers even
  when the decoded body is unrelated. Body-only invalidation misses these writes.
- Unrelated writes can evict useful routes. Concurrent readers can race.

Cold scans and frequent routing writes can still delay passes. Measure warm
passes after deployment to determine how much time remains elsewhere.
