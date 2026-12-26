# P6a review P2: channel index reads span snapshots and the search cache survives Reopen

Recorded 2026-12-26. State: fixed in the change that adds this record; not
proved locally (no Go build or test run in this lane; lane CI must prove the
tests).

**Problem.** Review of P6a (`fe0e9e40a`) found four defects in the new caches:

1. `eventChannelIndex.load` read the channel window's objects and bodies with
   `ListObjectsByMetadata` and then read their row ids with a second query.
   The two reads are separate snapshots. A row inserted, deleted or updated
   between them can leave an object with no row id (the map lookup returned
   zero silently), give a window drawn from two states, or pick a different
   tie set at the boundary.
2. `eventChannelIndex.refresh` read a row's header (`obj_id` and
   `og_meta_channel_id`) in one query and its body with `GetObject` in another.
   A move, replacement or deletion between them attaches one snapshot's
   header to another snapshot's body.
3. Both window queries ordered only by `updated_at DESC`; rows sharing an
   `updated_at` at the window edge had no explicit tie order, although
   `olderInWindow` and `compareChannelEvents` assume `updated_at DESC,
   obj_id DESC` (the recency index walk).
4. `searchIndex` was not reset by `Reopen`. A restore or base install can
   reuse a doc id and revision id with different text; the adopted store then
   ranked with the old database's terms and lede while snippets came from the
   new database's head.

**Evidence.** Static review of P6a: `event_channel_index.go` lines 240-296 and
348-368 split the reads as above; `open.go` resets story, conversation, inbox
cursor and event-channel caches on `Reopen` but not `searchIdx`;
`searchFixtureDoc` reuses `rev-<doc>-1` across independent stores, so the same
key can carry different bodies. No live failure observed.

**Fix.** New objectgraph scoped reads return an object's row, row id and (for
refresh) its metadata field value from one query, check the reader gate, and
order equal `updated_at` explicitly by `obj_id DESC`. The channel index uses
them and rejects a non-positive row id. `searchIndex.reset` clears the map
under its mutex and `Reopen` calls it. No per-channel cache cap is added.

**Remaining error.** The channel cache's cardinality is bounded per channel
(`eventChannelWindow`) but not across channels: every distinct channel read
since the last reset keeps its window until Close, Reopen, a retire op or the
vocabulary migration. That residual is documented in the change entry; an LRU
or learned eviction bound is deferred until a live profile shows channel
cardinality as the cost. The fix is only statically reviewed here; lane CI
must run the package suites.
