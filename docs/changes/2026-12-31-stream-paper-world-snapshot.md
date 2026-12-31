---
date: 2026-12-31
title: Stream the Paper world snapshot under one read transaction
class: red
---
What: Build the private world snapshot one live object at a time. SQLite
seeks the six kinds in the existing scope index and joins each body by
object ID. Keep canonical order within each kind. The maps for distinct
kinds are disjoint. Keep the read slot, pre-read gap, reader checks,
pending writes and cache invalidation. A missing body fails the load.
Log row count, slot wait, elapsed time, phase and outcome without identifiers.

Why: Three consecutive Paper loads on af0efed05465 hit five minutes while
loading 1.57 million objects. Stacks showed the horizon sweep blocked before
Front review, with ingestion and Story Texture also waiting. Keep the deployed five-minute
deadline for the full scan, including slot wait, reads and decoding.
The [incident record](../problems/paper-forecast-checks-burn-two-cores-and-a-failed-write-drops-the-snapshot-2026-12-24.md)
describes the earlier timings. Waiter and routing deadlines stay unchanged.

Replaced: Materializing and sorting the entire header set, fetching all
bodies in batches and copying the resulting slice before decoding.
Non-SQL backends retain their existing LoadScope implementation.

Proof: Local SQLite tests exercise reader scope, tombstones, compressed
bodies, missing bodies, cancellation, slot contention, index selection and
a concurrent writer across two kinds. Split SQL cache tests inject a
write before read commit, invalidations and read commit failure. Staging timing, RSS, WAL retention
and a fresh editorial publication are unproved. The read transaction now
includes decoding, so a slow load can hold a WAL reader longer.

Undo: Revert the commit. There is no change to schema, stored objects,
tape, writer authority or the public edition.
