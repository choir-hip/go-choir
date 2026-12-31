---
date: 2026-12-31
title: Stream the Paper world snapshot under one read transaction
class: red
---
What: Build the private world snapshot one live object at a time. SQLite
seeks the six kinds in the existing scope index and joins each body by
object ID. Keep canonical order within each kind. The maps for distinct
kinds are disjoint. Keep the pre-read gap, reader checks,
pending writes and cache invalidation. A missing body fails the load.
Log row count, slot wait, elapsed time, phase and outcome without identifiers.

Why: Three consecutive Paper loads on af0efed05465 hit five minutes while
loading 1.57 million objects. Stacks showed the horizon sweep blocked before
Front review, with ingestion and Story Texture also waiting. The first stream
on 795b4e84496c still reached only 535,155 rows in five minutes. At that
rate the full pass needs about 14 minutes 41 seconds. Give the detached
load 25 minutes including queueing and decoding only on guarded readers.
A stream retains the same large-read slot as filtered snapshots. Beat routing and
unguarded loads retain five minutes. Coalesce pending assignments by
destination, including backing hashes, with at most 4,096 distinct keys.
A tombstone, malformed update or overflow still invalidates the load.

Check before opening, every second and before commit. Cancel after a
minute without row progress, 1 GiB of observed WAL growth from the lowest
sample, a 4 GiB WAL, less than 2 GiB free or a failed measurement.
Writers can overshoot between samples. Existing maintenance owns resets.
A canceled read publishes nothing. A new attempt needs a fresh transaction.
The [incident record](../problems/paper-forecast-checks-burn-two-cores-and-a-failed-write-drops-the-snapshot-2026-12-24.md)
describes the earlier timings. Waiter and routing deadlines stay unchanged.

Replaced: Materializing and sorting the entire header set, fetching all
bodies in batches and copying the resulting slice before decoding.
Non-SQL backends retain their existing LoadScope implementation.

Proof: Local SQLite tests exercise reader scope, tombstones, compressed
bodies, missing bodies, cancellation, slot contention, index selection and
a concurrent writer across two kinds. Split SQL cache tests inject a
write before read commit, invalidations and read commit failure. A writer
crossed a reduced WAL threshold during a read. The read failed, TRUNCATE
succeeded and a fresh scan completed. Local tests also cover stalls,
filtered reads timing out behind a stream, routing deadlines and repeated versus
distinct pending assignments. Staging timing, RSS, WAL retention
and a fresh editorial publication are unproved. The read transaction now
includes decoding, so a slow load can hold a WAL reader longer.

Undo: Revert the guarded completion commit to restore the
five-minute timer and per-operation pending log. There is no change to schema, stored objects,
tape, writer authority or the public edition.
