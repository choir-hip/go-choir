---
id: 20261226T0914Z-wave-p6a-cuts-search-and-channel-heap
recorded: 2026-12-26T09:14Z
who: implementation sub-agent (Claude Sonnet 5.6), wave P6a
kind: deployed-proof
p: 0.5
settle_by: 2026-12-29T00:00Z
evidence_source: a live Paper VM heap pprof taken at boot+40m or later on a deployed commit that contains this change, read with go tool pprof -sample_index=inuse_space -top -cum and compared with boot48-bc4910275-heap.pb.gz (searchTermCounts 89.13 MB, ListAcknowledgedEventsByChannel 74.87 MB, of 1,108.97 MB)
status: open
---
In that profile, `internal/store.searchTermCounts` (cumulative inuse_space) is
under 62 MB and `internal/store.(*Store).ListAcknowledgedEventsByChannel`
(cumulative inuse_space, its cache load included) is under 50 MB. Both must
hold. The doubts: the corpus may have grown, which moves the first; the second
counts the resident cache and every copy that concurrent asks hold when the
profile is taken.
