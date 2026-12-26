---
date: 2026-12-26
title: compact story search index and cached coordination-channel read
class: orange
---
What: The corpus search's per-head entry (`internal/store/search_index.go`) no longer keeps the head's text. It keeps `StoryLede` of it, computed once when the head is indexed, and its terms as one sorted byte stream (length, bytes, count, with an offset every 16 terms for binary search) in place of an 8-byte `{end, count}` table. A search reads a head's text again only for the returned content matches, to cut the snippet. `ListAcknowledgedEventsByChannel` is answered from a per-channel cache of the newest 10,000 rows by `updated_at` (`internal/store/event_channel_index.go`). A channel is loaded once with the old window query stated with an explicit tie order (`updated_at DESC, obj_id DESC`, the recency index walk and the eviction rule); event writes note their ids (`objectgraph.KindWatch`: the SQL store's writes, and `finalizeBatch` for the tape's projector); the next read reads only the noted rows again. The load and each refresh chunk use new scoped row reads in `internal/objectgraph/object_rows.go` (`ListObjectsByMetadataNewestWithRowID`, `GetObjectsByIDsWithMetadataField`) that return the object, body, row id and channel metadata from one row of one query and apply the read gate, so row ids cannot come from another snapshot or silently read zero. `searchIndex.reset` clears the search entries under its mutex, and `Reopen` calls it so an adopted database cannot rank with the old database's terms and lede while snippets come from the new head. An object-retire op, the vocabulary migration, `Close` and `Reopen` drop the channel cache. Every read returns copies. No schema or tape change.

Why: the live Paper VM `bc49102755fe` heap profile at boot+49m (`boot48-bc4910275-heap.pb.gz`, 1,108.97 MB live) held 89.13 MB (8.04%) in `searchTermCounts` (58.59 MB term table, 30.54 MB term strings), with every indexed head's full body resident beside it, and 74.87 MB (6.75%) in `ListAcknowledgedEventsByChannel`, which read, decoded and sorted up to 10,000 rows on every System1 ask, story record read, act gate and disclosure tap.

Proof: Go benchmarks on an Apple M1 at load average about 12, old code (copied into the tests) and new in one run.

| what | before | after |
| --- | --- | --- |
| live heap, 5,000 indexed heads of about 5 KiB | 62.85 MB | 21.82 MB |
| the same without the old entry's body (term storage alone) | 31.84 MB | 21.82 MB (lede included) |
| channel read, 5,000 events of about 1 KiB | 62 ms, 42.6 MB, 289,814 allocs | 1.2 ms, 6.4 MB, 4 allocs |
| channel read, 10,000 events | 156 ms, 83.1 MB, 579,818 allocs | 2.1 ms, 12.8 MB, 4 allocs |
| 10,000 events, one new event between reads | the same as above | 3.2 ms, 12.8 MB, 114 allocs |
| 10,000 events, first load | the same as above | 150 ms, 92.5 MB, 649,724 allocs |

`-race` tests compare the channel read with the old query over random writes, replacements, moves, tombstones, deletes, ties, window truncation, watch overflow, tape-bound, projected, sealed, stamped, retired, migrated and reopened writes and concurrent readers, and compare search results, snippets included, with a ranker that holds the bodies; the 115 search, channel, event-table and call-site tests pass under `-race`. The whole `internal/store` suite is not proved locally: its one `-race` run, at load average above 200 on 8 cores, failed `TestSeederRefusesWhenTheHeadsDiffer` (which also fails on the base commit at that load) and hit the 40-minute timeout, so the lane's CI run must prove it. Not proved on staging: claim 20261226T0914Z-wave-p6a-cuts-search-and-channel-heap.

Costs: the channel cache is new resident memory (16.5 MB for 10,000 events of about 1 KiB), in exchange for the per-read garbage and copies. Each read still copies every record and payload it returns (most of the 12.8 MB). The first read after a boot or a retire run costs what one read cost before. Channel reads of one store run one at a time. A content-matched search hit now costs one head read; if that head cannot be read by then, the hit is returned with no snippet. Refresh chunks fetch bodies for noted rows on unloaded channels too (the coherent row read), where the earlier split read fetched headers only for them. Residual: the channel cache bounds rows per channel (`eventChannelWindow`) but not the number of channels; every distinct channel read since the last whole-index drop keeps its window until `Close`, `Reopen`, an object-retire op or the vocabulary migration. No arbitrary cap is added; an eviction bound awaits a live profile that shows channel cardinality dominating.

Follow-up proof (review P2, 2026-12-26): not proved locally; per lane instruction no Go build, tests or race suite ran here. Static review only; the lane CI run must prove `internal/objectgraph` and `internal/store`, including the new scoped-row tests, `TestEventChannelIndexSameTimestampBeyondWindow` and `TestSearchIndexResetsOnReopenOntoAnotherFile` (claim 20261226T1035Z-wave-p6a-channel-snapshots-search-reopen). The P6a local numbers and test result above predate this follow-up.

Replaced: the `{end, count}` term table and the resident head body in each search entry, the query, decode and sort on every channel read, the split object-then-rowid and header-then-body channel reads, the unordered tie at the window edge, and the search cache that survived `Reopen`.

Undo: `git revert`; nothing persisted changes.
