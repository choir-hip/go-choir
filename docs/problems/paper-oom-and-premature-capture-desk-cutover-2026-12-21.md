# Paper VM OOM-killed at 7.7 GiB, publishing stopped after the premature Capture Desk cutover, and telemetry retirement spun for 10 minutes (2026-12-21)

Standing: governing | kind: happened | settled-by: a deployed build on `vm-1669020adcece51c2f5ff9b6df399ef5` where the public paper publishes again, autoputer has no further kernel OOM kill, and a full telemetry-retirement wake leaves `/health` answering with no `store_stalled` over 60 s | note: rescue deployed on staging/Paper VM at `f11221a59` (`2026-12-22T02:46Z`); minute-7/minute-12 proof shows 0 OOM kills and bounded memory; remaining transient `read_pool{max_open=4}` `store_stalled` under 12 concurrent runs is still open

## Problem

The public paper (`choir.news`) stopped publishing at `2026-12-21T22:22:48Z`,
right after Wave 3 (`cb4a68cc4`) deployed. From `23:14Z` (`da886f7dd`) the
`autoputer` guest entered a 7.7 GiB Linux OOM-kill loop (four kills by
`01:03Z`) and 10+ minute `store_stalled` lockups. Four independent causes were
proven from the paper VM traces and live `go tool pprof` heap profiles.

## Evidence

All read-only from Node B and the paper VM
`vm-1669020adcece51c2f5ff9b6df399ef5` (`console.log`, `console.log.2`).

### 1. Premature Capture Desk cutover left capture arrival with no live consumer

`cb4a68cc4` changed `internal/agentcore/capture_arrival.go` so
`commitCapturesRecord` called `stampCaptureDeskRouted` instead of
`withIntakeTask`: the arrival record got `Captures.RoutedTo = "capture_desk"`,
which `store.RecordWakesReader` treats as waking no one, and no management
task was minted.

In the code at `6898dccd7`, `internal/agentcore/wm_capture.go` and
`internal/agentcore/wm_newsroom.go` only write world-machine `Source`,
`Backing` and `surprise_cast` hypergraph objects (`choir.wm_*`). Nothing in
the Capture Desk wakes `management:<owner>`, wakes a `texture:<doc>` story, or
opens a new story. The story-opening wake path was the per-arrival intake task
`withIntakeTask` used to mint. Once a poll no longer minted it, new captures
stopped opening stories; publishing stopped at `22:22:48Z`.

### 2. Four concurrent full-scope snapshots and the single SQLite writer connection

`console.log.2` (`23:23:53Z`–`23:28:23Z`) shows four goroutines
(`g=510873`, `g=511260`, `g=510582`, `g=511032`) all inside
`objectgraph.(*SQLStore).ReadObjectSnapshotFiltered` at the same time,
immediately before the kernel killed the process:

```
Out of memory: Killed process 721 (anon-rss:7689932kB)
```

The three kernel OOM kills were at `23:29:46Z`, `00:10:43Z` and `00:32:16Z`
(7.69–7.72 GiB anonymous RSS).

Each `worldmachine.Snapshot` materialized a full copy of the scope; four at
once multiplied the peak past 7.7 GiB, and the leftover read-pool connections
starved `/health`. On top of that:

- `internal/store/worldmachine.go` passed `s.ogStore` — the SQLite write
  connection (`max_open=1`) — to `worldmachine.NewStore`, so every
  `wm.Snapshot` (for example `wm_newsroom_bootstrap` at 27 s, `wm_capture`,
  `wm_bundle`, `story_publish`) blocked the one writer.
- `rt.store.WorldMachine(owner, computer)` built a brand-new uncached
  `worldmachine.Store` on every call, and
  `evaluateNewsroomSurprisesAfterIngest` called `wm.Snapshot` twice right
  after `IngestCapturesBatch` had called it.

### 3. `RetireTelemetry` / `retireMatchExists` 10-minute CPU and `json_each(?)` storm

`console.log` (`00:46:30Z`–`00:56:25Z`) shows `g=301298` (`retireMatchExists`)
spinning continuously for more than ten minutes inside
`lib._sqlite3BtreeInsert`, `lib._sqlite3VdbeMemSetText < lib._bindText` and
`lib._sqlite3RunParser`, while `PID 3184` could not answer `/health`.

`internal/store/telemetry_retire.go` walked every hour from the oldest row to
the cutoff even when `found == false` (empty already-retired hours): there was
no rest and no cap (`ops++` only ran when a row matched), and each empty hour
bound and re-parsed the giant `*cited` JSON array through
`NOT IN (SELECT value FROM json_each(?))` twice. In parallel
`g=301286` (`ListObjects`) held `write_pool`.

### 4. `worldmachine.detectEmergentBeatsIndexed` allocated 6.57 GiB (94.19% of live Go heap) at minute 5

Live `go tool pprof` heap profiles collected directly from `PID 3797` on
`vm-1669020adcece51c2f5ff9b6df399ef5` (`10.200.95.2:8085/internal/debug/pprof/heap`)
caught the OOM spike red-handed across three timestamps:

- **T0 (`01:11:44Z`, 4m uptime):** `autoputer` RSS `1.01 GiB` (`409 MB` Go
  `inuse_space`); one `worldmachine.(*Store).Snapshot` during
  `BootstrapNewsroomTree` allocated `1,435.97 MB` (`1,079.66 MB` inside
  `ReadObjectSnapshotFiltered`).
- **T1 (`01:12:26Z`, 5m uptime):** baseline RSS settled to `763 MiB` (`438 MB`
  Go `inuse_space`, `6.54 GiB` `MemAvailable`).
- **T2 (`01:14:25Z`, ~7m uptime, right after the 5-minute `startWMHorizonSweep`
  fired `DetectAndPromoteEmergentBeats` at `01:12:54Z`):** RSS jumped from
  `763 MiB` to `7.37 GiB` (`VmHWM 7.53 GiB`, `MemAvailable: 50 MiB`). Go
  `inuse_space` was `6,971.36 MB`, of which **`6,566.24 MB` (`94.19%`)** was
  live inside `worldmachine.detectEmergentBeatsIndexed`
  (`internal/worldmachine/newsroom.go`):
  - `b.coEntityCnt[co]++`: `3.04 GB`
  - `b.sourceSet[sid] = struct{}{}`: `1.55 GB`
  - `b.outletSet[o] = struct{}{}`: `933.26 MB`
  - `outlets: normalizeIDs(outlets)` (re-copying `idx.underlyingOutlets(id)`,
    which was already deduplicated, sorted and cached in `idx.outletsCache`):
    `655.29 MB`

The function built `buckets := make(map[string]*entityBucket)` holding five
nested maps for every unowned entity across all historical offbeat items at
the same time.

### 5. Live deployed proof on `f11221a59` (2026-12-22)

Staging and the paper VM refreshed to `f11221a59` at `02:46Z`
(`/health` `build.commit=f11221a598748760682004d4372ead1cd0d13790`).
Minute-7 and minute-12 `procmem`/`pprof` reads on
`vm-1669020adcece51c2f5ff9b6df399ef5` showed:

- `0` kernel OOM kills in the current boot;
- `autoputer` RSS `1.71 GiB`, `MemAvailable` `5.51 GiB`;
- `worldmachine.detectEmergentBeatsIndexed` `0` samples, down from
  `6,566 MB` (94.19% of live Go heap) before the rescue;
- live `management_task` opening and feeding stories again.

The new `scripts/check-live-paper-health` gate run from the Mac at `03:14Z`
also caught the remaining error: `/health` still returned `503 store_stalled`
transiently under 12 concurrent runs while `autoputer` RSS was `3.70 GiB` and
the newest front story was `29.5 min` old.

## Belief

These are four separate defects that lined up into one outage:

1. live capture arrival needs a wake consumer; the premature cutover removed
   the only one (the intake task) before the Capture Desk had one to replace
   it;
2. `detectEmergentBeatsIndexed` must stream one anchor entity at a time over
   item indices using reusable `clear()`ed scratch maps, defer `coEntityCnt`
   until an anchor actually passes all qualification filters, and share
   `idx.underlyingOutlets(id)` without re-copying through `normalizeIDs`;
3. full-scope object-graph snapshots must be serialized per store and read on
   the read pool, with one shared, singleflighted, invalidated cache per
   `(owner, computer)` scope instead of uncached scans on the write connection;
4. telemetry retirement must jump directly to the next matching row with one
   indexed lookup, check the cheap header-only probe before evaluating any
   cited-exclusion query, and pause on skipped slices without capping skips
   early (so a cited-only backlog never stalls uncited retirement or
   partition-day retirement across restarts).

## Remaining error

- The rescue is deployed at `f11221a59` with the minute-7 and minute-12 proof
  above, but it is not fully settled yet: transient `read_pool{max_open=4}`
  `store_stalled` saturation still surfaces under 12 concurrent runs
  (`/health` returned 503 at `03:14Z`), and a full telemetry-retirement wake
  leaving `/health` answering with no `store_stalled` over 60 s has not yet
  been observed.
- Whether the Capture Desk's world-machine objects can replace the intake task
  one day is not established here and is deliberately left for a later change
  once the Capture Desk actually opens and feeds stories.
- The full memory high-water mark and read-pool wait distribution over a
  longer live window on the paper after deploy must be read back from the VM
  console.
