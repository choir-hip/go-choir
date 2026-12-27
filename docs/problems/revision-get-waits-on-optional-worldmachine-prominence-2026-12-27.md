# A revision GET waits on optional prominence and can outlast the proxy's 30 s

Date: 2026-12-27. Status: structural assessment and failure-first probes only; no
runtime change in this checkpoint. Mutation class of the eventual fix: orange
(runtime read behavior); rollback: revert. Non-docs-only landings carry
`Ring-Expedite` for the Paper revision/publication availability defect.

## Incident observed (not yet proof of the exact stall)

The Paper booted at 03:35:35 UTC. Read-only observations from that window:

- A document GET succeeded.
- Single-revision source-graph loads completed in 15, 10, 19, 60 and 11 ms at
  03:43:13, 03:43:48, 03:46:15, 03:56:46 and 03:57:21 UTC.
- Four requests then failed as proxy 502s after 30 s awaiting headers, and one
  publish was cancelled before its corpusd POST.
- Shared world-machine scope body loads timed out at 03:43:13, 03:46:15,
  03:55:15 and 03:56:45 UTC.

Those are timing observations, not a goroutine dump or a traced stall. They do
not prove which lock, scan or pool delayed the world-machine load. The static
path below is the load-bearing risk the timestamps are consistent with.

## Static path (pinned at 5e0ea3e136)

`GET /api/texture/revisions/{id}` (`HandleTextureRevision`,
`internal/textureowner/texture.go:1514`) authenticates, reads the revision and
its source graph, then calls `h.storyProminence(r.Context(), rev)`
(`texture.go:1539`). The internal host route
`HandleInternalTextureRevision` (`texture.go:958`) reaches the same optional
field through `autoputerTextureRevisionResponseFromRecord` (`texture.go:1010`,
caller at `texture.go:1019`). These are the two `storyProminence` callers.

`storyProminence` (`texture.go:1028`) calls
`Runtime.StoryProminenceScore` (`internal/agentcore/wm_prominence_story.go:15`),
which calls `AcquireSharedSnapshot(wmKernelContext(ctx))`
(`internal/store/worldmachine.go:21` -> `internal/worldmachine/store.go:208`).
`SnapshotCache.get` (`internal/worldmachine/snapshot_cache.go:408`) on a cold
entry starts one `runLoad` goroutine per scope with
`context.WithoutCancel(ctx)` and a 90 s `snapshotLoadTimeout`
(`snapshot_cache.go:16-19, 435-438`). The load calls `Store.loadSnapshot`
(`store.go:257`) -> `ScopedBackend.LoadScope`
(`internal/objectgraph/wm_backend.go:63`) -> `SQLStore.ReadObjectSnapshotFiltered`
(`internal/objectgraph/sql_store.go:885`), serialized per SQLStore through
`snapshotSem` (`sql_store.go:551-563, 900`). The HTTP handler waits in
`SnapshotCache.get` until the load finishes or its own request context ends.

The proxy reads the same revision GET for publication
(`internal/proxy/platform_publish.go:312`, `fetchAutoputerJSONWithContext` uses a
30 s client timeout, `internal/proxy/handlers.go:515` and
`internal/proxy/platform_publish.go:806`). The handler writes no response
headers until `storyProminence` returns. Therefore an optional field can consume
the whole 30 s response budget, fail the publish's revision read with the
generic 502 (`docs/problems/story-publishes-fail-loading-the-private-revision-2026-11-20.md`),
and cancel the request before the corpusd POST. The publication is marked a gap
and is not retried by that path.

`document` GET (`HandleTextureDocument`) does not call `storyProminence`; that
matches the observation that the document GET succeeded while revision reads
later timed out. Source-graph timings are logged by
`attachTextureSourceGraphObjects` (`texture.go:1337`) before `storyProminence`;
15/10/19/60/11 ms source-graph reads do not bound or rule out the wait after
them.

## Structural assessment

The real object is not "slow source graph" or a missing revision. It is an
optional derived score (`prominence *float64`, absent when unavailable) placed
on the critical path of a read that is also a publication prerequisite. The
load-bearing variable is whether a revision GET waits for, starts, or joins a
full-scope world-machine snapshot load. Two independent clocks bound the
symptom: the proxy client's 30 s deadline and the snapshot cache's 90 s detached
load timeout. A request that waits on either is a publication availability
failure even though the field is optional.

Selected cognitive transforms (from `skills/cognitive-transform-portfolio`):

1. **Boundary transform** — move the optional score across the response
   deadline boundary. Required revision bytes, source evidence and auth are
   synchronous; an optional derived score must not hold the required answer.
2. **State machine** — enumerate cache states: cold, load-in-flight, ready,
   invalidated/reset, rebuild/apply under mutex, failed. Each state needs an
   explicit revision-GET answer; "wait for loading" is one bad transition in
   the cold/in-flight states.
3. **Invariant / counterexample search** — the invariants are explicit nil on
   unavailable, never a fabricated default (0 or 0.5), exact ready score
   including explicit 0, owner/computer scope isolation, invalidation never
   serving stale state, auth before any score work, and evidence fields
   unchanged. A bounded-wait or per-request goroutine counterexample still adds
   latency or goroutine pressure under a stalled load.
4. **Pareto / coverage-risk tradeoff** — without changing the response contract,
   availability and prominence coverage on the very first cold read trade off
   directly (see below).

### Invariants and hazards to preserve

- **Optional nil on unavailable:** missing snapshot, load error, timeout,
  invalidation, or a busy cache must omit `prominence`; it must not invent 0,
  0.5, or another default. A stale score from before an invalidation must not
  serve.
- **Ready score including explicit 0:** a ready snapshot with a normalized
  score, including a valid `0`, must return that exact pointer/value. `0` is a
  present score, distinct from absent/nil.
- **Mutex held during cache rebuild:** `SnapshotCache.mu` is one mutex for all
  scopes. `ApplyObjects` holds it while `copyHeld` clones touched maps, applies
  operations and calls `refreshForCollisions` (`snapshot_cache.go:177-272`).
  `runLoad` holds it when applying pending writes and publishing an entry
  (`snapshot_cache.go:500-518`). `view` holds it while running its callback
  (`snapshot_cache.go:350-369`), so computing a score inside `view` would hold
  the cache-wide mutex across scoring. A non-blocking score read must not wait
  behind a long rebuild/copy or hold that mutex during scoring; if it cannot
  safely read a ready entry without waiting, returning nil is preferable to
  delaying the response or serving partial state.
- **Stale scope / invalidation:** cache entries are keyed by
  `Scope{OwnerID, ComputerID}` and guarded by `gens`/`reset`; writes call
  `ApplyObjects` or `Invalidate` (`snapshot_cache.go:97-120, 126-282`) and
  `Reset` runs on Reopen (`internal/store/worldmachine.go:55-65`). A ready-only
  path must check the same scope and generation/reset state, and must not serve
  a completed entry that has been reset or a snapshot from another owner or
  computer.
- **No per-request detached leaks:** `SnapshotCache.get` already detaches the
  one shared load from the first caller (`context.WithoutCancel`, 90 s). A fix
  that launches a goroutine per request to wait for/trigger loading adds
  goroutines proportional to stalled traffic. Prefer a cache-only read that
  starts no work; if a load is triggered at all it must remain the existing
  shared singleflight and not a per-request waiter.
- **Auth, gates and evidence:** public revision GET requires authenticated
  owner identity (`authenticateUser`); internal GET requires
  `requireInternalRuntimeCaller` (host peer plus `X-Internal-Caller: true`) and
  an owner header. Revision bytes, `body_doc`, inline `source_entities`,
  `source_refs`, `source_entity_objects`, `source_graph_status` and hash must
  not change or disappear when prominence is unavailable. Publication gates
  (`private_embeds` refusal, detached-source check, owner/doc/revision match)
  and corpusd publication still see the same revision record; only the
  optional prominence value can be nil.

### Options and coverage-risk tradeoff

| Option | Cold/stalled revision latency | Availability | Prominence coverage | Residual risk |
| --- | --- | --- | --- | --- |
| Status quo: wait on `AcquireSharedSnapshot` | up to 90 s load / request deadline | proxy 502 at 30 s; publish cancellation | full when load completes | publication gaps, stacked handlers |
| Bounded wait (e.g., ms timeout) | adds bounded wait to every cold read | better, still a deadline in the publication read | warm/quick loads only | timer/per-request wait; tail still fails under load |
| Cache-only peek, nil if not ready | no added wait | revision GET and publication stay available | misses until another producer warms the scope | cold/early revisions publish without prominence; coverage must be measured |
| Trigger shared background load and return nil | no added wait | available | warms after a load | request traffic starts expensive full-scope scans; must reuse singleflight, not per-request goroutines |

The conservative direction requested here is: keep ready scores and explicit 0,
return nil (omit the field) whenever a ready snapshot cannot be read without
waiting, do not fabricate a default, and do not make publication wait on the
optional field. The accepted coverage cost is that a publication whose revision
is read before the scope is warm (or during a stalled rebuild) can carry no
prominence value; that is preferable to a canceled corpusd POST and a permanent
version gap. The tradeoff must be measured after any runtime fix (rate of
revision GETs/publishes with nil prominence while cache cold or busy), and no
runtime implementation is made or proved by this checkpoint.

## Evidence plan (this checkpoint)

- Failure list and deterministic expected-red probes live in
  `internal/textureowner/texture_revision_prominence_availability_test.go`.
- Probes drive the actual public and internal revision GET handlers with the
  real store/runtime and a deterministic barrier on the store's single
  full-scope `snapshotSem` slot. They assert prompt 200 with no `prominence`
  under a stalled snapshot, exact ready score (0.8 and explicit 0) without
  re-loading, no stale score after Reset/invalidation, and auth/evidence
  preservation.
- The barrier is released and handler goroutines drained through `t.Cleanup` on
  every failure path; liveness timeouts are safety ceilings only, with barrier
  channels doing the synchronization (no sleeps to assume a state).
- Not provable with the current black-box seam: a deterministic barrier that
  holds `SnapshotCache.mu` inside a rebuild (needs an explicit test seam after a
  design is chosen). That hazard is recorded above and must be covered by the
  eventual runtime fix's review/tests.
- No local Go build or test was run in this lane; execution and the objective
  forecast settle in lane CI.

## First CI and matched publication windows, 2026-12-27 UTC

Run 52055187250 on 3bf37252a8 reproduced zero of three responses within
two seconds on each handler while the snapshot slot was occupied. Both
invalidated and other-scope tests timed out on both handlers. Ready 0.8,
explicit zero and auth controls passed. The independent static hang guard
failed on the unbounded fixture release. Commit 32dae88782 bounded the wait
and passed that script locally. These runs do not split live mutex, load and
score durations.

| Window UTC | First versions with score | Updates with score |
|---|---:|---:|
| 03:07:01.512–03:35:35.256 | 15/15 | 7/7 |
| 03:35:35.256–04:04:09 | 2/13 | 2/2 |
| 04:07:30–04:36:03.744 | 15/16 | 13/13 |

All 66 public automatic versions had external manifest bodies verified by
size and hash. Inline SQL bodies were null throughout and cannot measure
coverage. No explicit zero or null occurred. The middle window had 15 host
publications from 22 paired attempts, six revision fetch timeouts and one
cancellation, plus one unpaired load. At 03:58:16 a first version persisted
but its acknowledgement failed. The guest error branch skips funnel
accounting and the conditional entity export. The original 03:43 item had
no host publication. At 03:59:46 another first version was acknowledged.

After sweep recovery all 29 attempts were acknowledged without retries.
Median source-graph load was 13 ms and median load-to-publication was 1.1 s.
All 18 latest versions agreed with the front, including one absence with no
late cache value. Two older cache revisions agreed numerically and four
rows lacked a cache entry. Eleven superseded versions had no current front
comparison. The guest response field and per-request eligibility versus
snapshot errors were unobservable. A ready-only change could permanently
lose a score for a version that would have obtained one by waiting.
