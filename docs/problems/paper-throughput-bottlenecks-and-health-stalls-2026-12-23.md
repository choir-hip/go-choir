# Live Paper throughput bottlenecks, Capture Router slowness, and health stalls (2026-12-23)

Standing: governing | kind: happened | settled-by: a deployed Paper VM boot logging `route_ms` in seconds rather than minutes with `stories_offered > 0`, and `scripts/check-live-paper-health` exiting 0. Measured on the live Paper VM (`6d7410ff03a8`, boot 01:27Z, read-only `console.log` and Node B Postgres capture metadata at 03:29-03:57Z).

## Problem

The paper's event layer and Capture Router moved only a few dozen events in
over two hours while the Paper VM approached memory and disk exhaustion. Four
separate throughput defects compound:

1. **A 26-minute Capture Router pass for one flush.** The 03:09:56Z flush
   resolved 79 captures in two Jev calls (`load_ms=10763 vec_ms=8078
   jev_ms=440027 route_ms=1579977`): routing alone took 26.3 minutes for 88
   events. Its immediate follow-up flush (`queued=108`) was still routing 32
   minutes later.
2. **Active-story matching starved to zero.** The same flush logged
   `stories_offered=0 stories_left_out=60 (request budget)` after
   `vector_unmapped=700` in a large chunk. Duplicate-story prevention got no
   stories offered in the main flush and the request still took 7.3 minutes in
   `jev_ms`.
3. **Capture Router classifications look stuck at zero origins.** Across the
   boot the router logged actions `{'open': 11, 'park': 219, 'search_1source':
   5, 'attach_quiet': 2}` and origins `{'0': 162, '1': 59, '2': 13, '3': 3}`:
   162/237 events had `origins=0` and 59 more had `origins=1` yet parked with
   `reason=not_promising` (`!hasScheduled`). The 3 searches that ran all
   succeeded (`new_origins=1` in 7-20 s).
4. **The world-machine capture score queue keeps filling and dropping jobs**
   (`worldmachine: capture score queue full (64); dropping score job`) during
   bursts of Texture `read_capture` calls, even after the 2026-12-22 queue
   priority fix.

At 03:39Z the host raised a `paper:health_unhealthy` alert: the Paper VM was at
3.84 GiB RSS plus 0.97 GiB `gvisor_sentry`, `state.db` was 99.5 GiB, and the
page-cache refault rate was 6,424/s. The boot was also running the derived-key
validation walk (for example `source_ref.doc_id: 1,826,000 of 3,831,239 rows
checked ... 115 rows/s`, about nine hours), and `/health` reported
`store_stalled` with all 12 read-pool connections in use and 6,003 writer
waits totalling 19.5 minutes.

## Evidence

- `console.log.1` (live boot `mq8cb6...`, 03:09:56Z):
  `event layer: resolved 79 captures in 2 calls: op=event_flush queued=79
  research_reads=22 calls=2 ... vector=936 vector_state=ok ...
  vector_unmapped=700 joined=13 minted=65 tentative=2 unresolved=0
  corroborated=2 cost_usd=0.00205 load_ms=10763 vec_ms=8078 jev_ms=440027
  route_ms=1579977`, then `event layer: flush begin queued=108` and
  `event layer: stories_offered=0 stories_left_out=60 (request budget)`.
- Same boot earlier: `capture router: pass events=83 ... search=1 park=66
  deferred=12 dur=20m24.215s`, `route_ms=1224215`; event lines were 14-111 s
  apart, mostly parked events with one member and no side effect. The
  recovery-invoked pass at 00:46Z took 5m34s for 8 events.
- Node B Postgres `og_objects` for `choir.web_capture` created since the
  01:27Z boot: 354 captures: `social:*` 237, `web:read` 79, `rss:*` 22,
  `rss:hn_*` 15, `official:*` 1. The social captures are Mastodon/Bluesky
  post URLs (`https://pubeurope.com/@fr/...`, `https://bsky.app/profile/...`)
  and the Hacker News captures are `news.ycombinator.com/item` URLs; Law L9
  rejects both as publishers, so `origins=0` is their correct classification.
  The 79 `web:read` captures are research reads (`Research=true`): their
  single-origin events are correctly `hasScheduled=false`, parked
  `not_promising` unless they match a held story. The 23 scheduled
  `rss:`/`official:` captures are valid external outlets and accounted for the
  search candidates (5 searched plus 22 deferred). No valid scheduled external
  capture was found misclassified as `origins=0` or `!hasScheduled`; Law L9 was
  not weakened.
- The same boot logged `objectgraph sql: derived keys ...` walking millions of
  rows at 115-375 rows/s, `store_stalled` on 12/12 read-pool connections, and
  `capture score queue full (64); dropping score job` at 03:45:37-46:15Z in
  bursts of Texture `read_capture` calls (each one a separate score job).
- Code reads: `routeTouchedEventsLocked` makes one `GetCommitmentRecord` (write
  pool), one `CaptureDispositionOf` and two `appendLearningRecord` calls per
  event; each `appendLearningRecord` is a separate `CommitInboxRecords` write
  with its own replay/head/conversation reads and a projection-tape append
  under the single writer. A 237-event boot therefore issues roughly 500
  store writes for learning records alone while the 99.5 GiB database is being
  scanned. In `resolveEventsWithOptions` the event-layer `idx.mu` is held
  across the Jev network call. In `eventQuestion` every capture repeats both
  a `criteria` map and a duplicate `choices` list for every candidate, and the
  optional held-story questions repeat the whole story option set once per
  capture; `eventPrepareChunk` then stops shrinking the base request the moment
  it fits, leaving zero budget for stories. In `wm_capture.go` every
  `ActionReadCapture` enqueues its own one-item score job, so eight concurrent
  Texture runs reading a dozen captures each can fill the 64-slot score queue.

## Belief

1. **Route slowness is store/tape call volume per event under the stalled
   99.5 GiB store, not routing arithmetic.** Batching the no-side-effect
   learning pairs (`park`, `attach_quiet`) into one `CommitInboxRecords` per
   pass, skipping the terminal-outcome read for a freshly minted generation,
   and prefetching capture dispositions concurrently removes the per-event
   store write/read storm while keeping forecast-before-action for
   `open`/`feed`/`search_1source`.
2. **The story budget is squeezed because the base request fills the token
   budget and story questions repeat bulky options.** Removing the duplicate
   `choices` field (the vendor and `intake_labels` use `criteria` keys only),
   and reserving story room by dropping unmapped peer noise, capture summaries,
   and then the weakest candidate events until at least one story fits, keeps
   the single-call discipline and offers active stories in the same call.
3. **`origins=0` and `origins=1` `not_promising` are not provenance bugs.**
   They are Law L9 rejections of social/aggregator leads and research reads
   respectively; the research-only events that should have matched a held
   story were additionally starved by defect 2. No Law L9 weakening is made.
4. **The score-queue flood is the caller still enqueuing one job per
   `read_capture` call.** Coalescing pending score items for the same
   owner/computer/run into the tail queued job (up to the per-call cap) makes
   queued score jobs scale with active runs, not with read count, without
   dropping captures or adding a model-call limit.

## Fix

- `internal/agentcore/event_layer.go`: drop the duplicate `choices` arrays;
  reserve story budget in `eventPrepareChunk` (drop peer noise, capture
  summaries, then weakest candidates until at least one held story fits);
  bound per-capture unmapped peer metadata candidates to `eventPeerChoices`;
  release `idx.mu` across the Jev call and retry backoff.
- `internal/agentcore/capture_router.go`: batch `park`/`attach_quiet`
  forecast+outcome learning records into one inbox commit per batch; skip the
  terminal-outcome store read for a fresh event generation; prefetch capture
  dispositions concurrently; keep incremental posterior updates in memory
  before the batch commit; refresh the learning cache after commit.
- `internal/agentcore/wm_capture.go`: coalesce pending score jobs with the
  same owner, computer, run and scorer up to `wmCaptureMaxScorePerCall`
  items.

## Remaining error

- Local unit tests cannot reproduce the live 99.5 GiB `state.db` page-cache
  refaults or the host tape latency; the deployed `route_ms` and `stories_
  offered` on the Paper VM after this fix are the proof still to be measured.
- The derived-key validation walk at ~115 rows/s and the underlying 99.5 GiB
  store / 6424 refaults/s remain a separate P0 substrate issue; batching the
  router lowers its sensitivity to that latency but does not fix it.
- Whether Jev accuracy holds after dropping the duplicate `choices` field is
  enforced by the existing request-shape tests; the vendor schema only reads
  `criteria` keys (SYSTEM1.md section 3.1, and `intake_labels` already sends
  no `choices`) but live answer quality is not re-measured here.
