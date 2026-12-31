# The Paper spends two cores on forecast checks, and a write that never started drops the shared snapshot

Date: 2026-12-24. State: fix built, not deployed.

## Evidence

A 60 s CPU profile of the live Paper at 06:17Z (build `ad43f91a9`) held 196 s of
samples, 327% of a core on a 4-vCPU guest.

- 50% was `worldmachine.hasIntersection`, reached from each Texture frame:
  `worldMachineFrameContext`, `StoryRelatedAndPredictions`,
  `neighborhoodFiltered`, `checkForecastIndexed`. It built a map of the
  forecast's joined entities for every candidate source. The candidates come
  from an index keyed by those same entities, so the answer was always yes.
- 20% was `buildNewsroomIndex`, reached from `newsroomGroundForecastDesks`,
  which called `BeatLifecycle` for each beat. Every call builds the whole index
  and reads one field.
- Garbage collection was a large part of both.

The console from 02:25Z to 06:18Z held 98 `begin condition tx: context deadline
exceeded` lines, 39 `capture ingest job failed` and 145 `capture ingest queue
full`. A goroutine dump showed Texture frames, the capture trust budget and the
citation writer all waiting in `SnapshotCache.GetOrLoad`.

## Belief

`Store.commitConditional` dropped the cached snapshot on any error. An ingest
job that used its 60 s waiting for a snapshot then tried to commit on an ended
context. Nothing was written, but the snapshot was dropped, so the next job
waited for a full reload (27 s when measured on 2026-12-22) on a guest already
short of CPU, and ran out of time the same way.

## Remaining error

The share of reloads caused by this path is inferred from the log lines and the
code; no line names the reason for a reload. A conflict or an append with an
unknown outcome still drops the snapshot, on purpose.

## 2026-12-31 P0 recurrence on af0efed05465

Clustering assessment. Slow capture ingestion, blocked Texture revisions
and the silent Front review share a cold world-model read. The previous
invalidation fix cannot help a read that never finishes. At 20:03, 20:08
and 20:13 UTC ReadObjectSnapshotFiltered logged deadline_exceeded at 300 s.
All 1,570,891 to 1,570,930 scanned headers survived. Iteration alone took
221 to 246 s. The last attempt fetched 752,596 bodies in 53.869 s before
discarding progress. An 18 s CPU profile at 20:15 attributed 38% of samples
to loading the scope. Guest stack samples at 20:16 and 20:17 placed
ensureNewsroomGroundForecasts in the horizon pass before refreshStaleFront,
citation emission, trust, prominence and ingest in the same cache wait.

The fastest measured body rate still implies 109 s for all rows on top of
the header pass. One alternative is a longer shared deadline alone. This
retains two copies of the object list and an unproductive header filter.
Instead stream the required body, kind, identifier and hash directly into
the private snapshot under a single SQLite read transaction. A slower
historical header scan reached 900,023 in five minutes. At that rate
the current scope needs 524 s before bodies. The initial proposal to allow 15 minutes
was dropped before deployment. Streaming must finish within the existing
five-minute shared budget, including decoding and slot wait.

Failure list before implementation. Reject an empty scope or kind list,
wrong reader, cross-computer or owner data, duplicate visits and tombstones.
Preserve canonical order within a kind, compressed bodies, backing hashes,
read-slot and transaction consistency. Fail a missing body, cancellation
or a decoder error without exposing a partial snapshot. Preserve non-SQL
backends. Check for an indexed seek without sorting a joined body. Neither
the speedup nor the subsequent editorial response is yet proved live.

Review failure list. The counting test wrapper falls back to the old
reader. Exercise concrete SQL stores with separate connections and a
write at the last point before the read transaction commits. Fail on a
lost pending write, a discarded invalidation, a cached partial result
after a missing body or a commit error, or a missing tombstone body
silently skipped. The slow header rate describes the previous algorithm.
Keep the deployed five-minute slot and WAL exposure bound for the first
streaming measurement. Record slot wait and failure phase separately.

Additional cache failures to exclude. A valid tombstone must invalidate
even when its body decodes. A read commit failure must discard pending
operations and retry from the concurrent writer's durable state.

### Dec 31 21:19 UTC — streaming still discards progress

On 795b4e84496c the first stream reached 535,155 of 1,570,935 rows in
300.002 s, zero slot wait, phase scan, deadline exceeded. The 18 s sample
had 5.96 CPU seconds, 52.68% Syscall6, with LoadBeatRouting and
persistBeatIndexV2 active. This does not isolate a CPU cause. Linear
projection gives 881 s. The shared timer guarantees repeated cold starts
at this pace. Extending it alone pins WAL and queues unrelated readers.
Splitting the transaction loses cross-kind consistency. Repeated updates
can also exhaust the pending log despite a small set of changed keys.

Failure list before the fix. Exclude a growing or already excessive WAL,
low disk, stalled SQL, lost cancellation, partial publication, a blocked
filtered reader, an extended beat budget and reload after repeated writes
to one key. Keep distinct writes bounded. Prove concurrent writer isolation
and retry with separate SQLite pools. Live throughput, memory during overlap,
write mix and WAL growth over a full pass remain unknown.

Review correction. The guarded reader also builds a full in-memory map.
The separate slot would defeat the one-materialization OOM safeguard.
Fail if another large filtered read enters during the scan. A waiter
can time out on its own deadline. Verify point reads remain independent.
