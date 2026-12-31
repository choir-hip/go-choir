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
Log row count, elapsed time and read commit success without identifiers.

Why: Three consecutive Paper loads on af0efed05465 hit five minutes while
loading 1.57 million objects. Stacks showed the horizon sweep blocked before
Front review, with ingestion and Story Texture also waiting. The full
shared load now allows 15 minutes based on the measured scan rates in
[the incident record](../problems/paper-forecast-checks-burn-two-cores-and-a-failed-write-drops-the-snapshot-2026-12-24.md).
Waiter deadlines and the narrow beat index stay unchanged.

Replaced: Materializing and sorting the entire header set, fetching all
bodies in batches and copying the resulting slice before decoding.
Non-SQL backends retain their existing LoadScope implementation.

Proof: Local SQLite tests exercise reader scope, tombstones, compressed
bodies, missing bodies, cancellation, slot contention, index selection and
a concurrent writer across two kinds. Staging timing, RSS, WAL retention
and a fresh editorial publication are unproved. The read transaction now
includes decoding, so a slow load can hold a WAL reader longer.

Undo: Revert the commit. There is no change to schema, stored objects,
tape, writer authority or the public edition.
