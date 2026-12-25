# Paper corroboration reads the wrong page, supply is narrow, and lanes choke at 4 slots (2026-12-24)

Standing: governing | kind: happened | settled-by: a deployed Paper VM boot logging `corroboration_pick` with corroboration-to-open conversion >= 70%, wider source/search/texture lanes without OOM, and `scripts/status-paper-throughput --boot` confirming throughput progress toward the 3x-10x target.

Mutation class: orange.

## Problem

On `c334b1aff` (`LIVE PAPER HEALTH: OK`, newest story 9.8–24.0 min, 0 open
alerts), the Paper is still far below the owner's 3x–10x throughput target.
Measured live on 2026-12-24:

- **Published throughput:** 82 distinct new stories today (00:00–22:30Z), 108
  yesterday, 80–172/day over the last 7 days (~3.6/hr 24h average; **7.0/hr**
  during healthy 12:00–22:00Z hours). Current 2-hour boot funnel at 22:29:38Z:
  `captures=270 events_routed=234 corroboration_started=29
  corroboration_found=29 two_outlet_ready=15 texture_started=15
  distinct_published=10 first_published=9`.
- **3x–10x target:** 3x = ~250–330 distinct stories/day (12–15/hr);
  10x = ~800–1,000 distinct stories/day (35–42/hr).
- **Calls and tokens per story:**
  - **12:00–22:00Z steady window (70 stories / 138 publishes):** 17.8 LLM
    calls/story (3.1 Texture runs × 5.8 mean calls/run; Research 13 runs, 11.7
    calls/run), 354k input/story (302k cached = 85%, 52k uncached), 9.8k
    output/story.
  - **Full 24h window (`scripts/status-paper-throughput --hours 24`, 90 new /
    110 updated stories):** 7,354 calls, 185.56M input (145.82M cached =
    78.6%), 3.87M output, 218 HTTP 429s — **81.7 calls/story** ($0.0818/story
    at Haiku 5.5 rates, **$7.37/day equivalent = 18.4% of $40/day Bedrock**),
    skewed by 00:00–12:00Z (e.g. 09:00Z spike of 1,358 calls) before the
    afternoon router/ground-forecast fixes.
- **Full-day gateway usage (00:00–22:30Z):** 6,862 calls
  (`chatgpt/gpt-6-luna` 4,469; `opencode-go/iceman-contributor-free` 1,426;
  `openrouter/*:free` 967 — hit its 1,000/day cap at 20:33Z), 173.1M input
  (135.1M cached, 38.0M uncached) / 3.70M output, **$0.00 paid** (`bedrock
  $0/$40`, `river $0/$10`, `openrouter $0/$5`, `chatgpt $2.93 sub`). Jev:
  2,249 calls in 24h (p50 156–184 ms, 0 failures, 0 429s).
- **Estimated token ceiling under existing budget:** Bedrock Claude Haiku 5.5
  alone ($40/day at $0.10/M in, $0.01/M cached, $0.50/M out) costs ~$0.0131 per
  story at the 12:00–22:00Z steady 85% cache profile (~3,050 stories/day ≈ 54k
  calls/day; ~990/day at 0% cache), or ~488 stories/day at the un-cleaned 24h
  rate (78.6% cache, 81.7 calls/story). Adding River ($10/day), Synthetic
  (sub), ChatGPT (`gpt-6-luna`, 1,358 calls in 09:00Z alone), and
  `iceman-contributor-free` gives roughly **60k–80k calls/day ≈ 3,500–4,500
  distinct stories/day** at steady efficiency. Today uses ~2.5% of steady
  capacity (or ~18.4% of Bedrock-only at the noisy 24h rate).

Tokens are not the bottleneck. Four upstream defects starve Texture:

1. **Corroboration reads the wrong page (~2x conversion loss).**
   `dispatchCorroborationSearch` takes ~40 search results and reads the first
   one from another outlet even when it covers a different event, then stops
   on `newlyFound`. Earlier 10-hour reads saw 254 searches find a new outlet,
   yet only ~90 led to a story opening; in 98 cases the fetched page never
   returned to its event, minting unrelated 1-origin events
   (`search_lineage_loop_proof`) or producing `cites 1 outlet` publish holds.
2. **Only 36 of 150 curated RSS/official feeds are active (3x–5x supply
   loss).** Over the last 30 days in `proj_capture_index`, only 25 of 129
   `rss:` feeds and 11 of 21 `official:` feeds captured anything (0 of 73
   Telegram, 0 of 1 GDELT), yielding ~726 journalistic captures/day against
   ~2,600/day from 27 `social:*` feeds.
3. **2,600/day `social:*` captures (64% of routed events) park at
   `origins=0`.** Sampling 200 recent social captures on Node B found 141/200
   (70.5%) overall and 32/34 (94%) from curated `social:bsky:*` newsrooms
   carry direct article links, yet all park `not_promising` because social
   hosts never count under Law L9 (`registry_social_test.go` keeps them
   `excerpt_only`).
4. **Narrow concurrency lanes.** `sourcePollLane = 4` already saturates at
   `slots=4/4 due_agents=22` with 2m22s waits on 64 sources (and
   `WriteCaptures` in `poll_source.go` used unbounded `ctx` instead of
   `pollCtx`); `corroborationSearchWorkers = 4` and Texture lane
   `MaxConcurrent = 8` are far below the Paper's headroom (RSS 2.44/4.5 GiB,
   Node B CPU 97% idle).

Also noted for follow-up (not changed here): `ground.news` leaking as a cited
outlet in one hold, and OpenRouter free retrying every 5–20m after exhausting
its 1,000/day cap instead of honoring `x_ratelimit_reset`.

## Evidence

- Node B Postgres `proj_capture_index` (30d / 24h) and `og_objects`
  (`choir.publication`, 7d / 24h) on 2026-12-24 22:30–22:36Z.
- Node B `go-choir-gateway` journal (2026-12-24 00:00–22:30Z) and Paper VM
  `vm-1669020adcece51c2f5ff9b6df399ef5` `console.log` (`paper funnel:` at
  21:14Z–22:29Z; dispatcher waits at 21:10:46Z–21:10:51Z with `slots=4/4
  due_agents=22..7`).
- Social body scan on 200 recent `social:*` captures from
  `/var/lib/go-choir/platform-artifacts/capture-bodies`: 141/200 (70.5%) carry
  outbound URLs; `social:bsky:*` 32/34 (94%).

## Belief

1. Asking Jev once per corroboration search (`corroboration_pick`, via
   `newJevJob`/`judgeJevJob`) to classify every other-outlet search result as
   `same`, `copy`, or `other` and reading only `same` results with
   probability `>= eventTentativeP` (0.5), highest first, will eliminate
   most wrong-page corroboration fetches and lift corroboration→open
   conversion markedly without weakening Law L9.
2. Widening `sourcePollLane` (4→12), `corroborationSearchWorkers` (4→12,
   `corroborationCompletionMax` 32→48), and Texture lane `MaxConcurrent`
   (8→16), and passing `pollCtx` to `WriteCaptures`, removes artificial I/O
   serialization ahead of Wave T2 RSS/official feed expansion.
3. Adding `scripts/status-paper-throughput` gives every landing a shared
   read-only evaluator that keeps restart windows explicit alongside funnel
   and token-ceiling metrics.

## Fix (Wave T1)

- `internal/agentcore/corroboration_pick.go` and `capture_router.go` /
  `capture_router_worker.go`: one `corroboration_pick` Jev job per search over
  other-outlet results; falls back to search order only when Jev fails or
  answers nothing.
- `internal/actorruntime/adapter.go`: `sourcePollLane` 4→12, Texture lane
  `MaxConcurrent` 8→16.
- `internal/agentcore/capture_router_worker.go`: `corroborationSearchWorkers`
  4→12, `corroborationCompletionMax` 32→48.
- `internal/researchtools/poll_source.go`: bound `WriteCaptures` with
  `pollCtx` (90 s `pollSourceTimeout`).
- `scripts/status-paper-throughput`: read-only funnel/boot/token-ceiling
  evaluator with `--selftest`.

## Remaining error

- Wave T1 fixes conversion and lane headroom, not the 36/150 RSS/official
  feed gap (Wave T2) or curated `social:bsky:*` outbound news-link leads
  (Wave T3).
- Jev latency and accuracy for `corroboration_pick` are unmeasured live until
  deployed on staging.
- Paper restarts from guest-affecting deploys reset boot funnel counters;
  evaluate active-hour rates via `scripts/status-paper-throughput`.

## Second reading: found pages do not reach the event that asked (Wave T1 live)

The first boot with Wave T1 (`f009643a5`, 23:44Z), after 45 feeds started at
23:47Z. Console of the live Paper, 23:47Z to 00:05Z:

- The pick works: 515 searches judged, 357 had at least one result about the
  same event (69%); no Jev failure.
- The found pages were then filed as new events. The flush of 00:02:46Z took 62
  found pages: 2 joined, **60 minted**. It logged `missing_unembedded=61`: a page
  just read has no vector, so its question offers only the 30 newest events, and
  the 545 events of the burst had pushed the asking event out of that slot. The
  page's search knows which event it was for, and that was not passed on.
- The same flush waited: `jev_ms=413567` for three Jev calls the gateway timed at
  under 0.6 s each. The rest was the wait for the router guard. Each finished
  search started another routing pass (20 to 60 s, up to 48 new searches) ahead
  of it, while 736 captures queued behind.
- 944 of about 1,470 events in the ten hours to 22:17Z were led by a post on
  Bluesky or Mastodon and parked with no search. Found later in review of the
  code: an event of an untitled post is stored with a blank headline, so no page
  could be matched to it.

A store write costs three round trips to corpusd under one lock (about 6 writes a
second at full load; about a tenth of that in normal hours). It lengthens a burst
and is not the limit in normal hours. Not changed here.

## Fix (Wave T3)

- A page a search read carries the event that asked (`eventInput.AskedBy`), and
  its question always offers that event. Jev still decides whether it joins.
- A completion leaves routing to the flush in flight, which routes the waiting
  events itself, so found pages are filed before new searches start.
- A post may lead one search, which must find two independent outlets. The post
  counts as no outlet (Law L9 is unchanged) and research reads alone still open
  nothing. A lead's claim and its learned success rate are kept apart from those
  of outlets' reports. When the results name fewer outlets than the story needs,
  no page is read.
- An untitled post's opening words are its event's headline.

## Third reading: the writers are the limit (00:12Z to 00:31Z)

148 stories opened in the first 46 minutes and 39 were published (60 an hour in
the last full reading). 129 stories then waited for one of 16 writer slots, the
longest 17 minutes. Over 42 writer runs a turn took 22 s at the median and 93 s
at the 90th percentile, of which our own part is 2.4 s; the rest is the model.
A 25 s CPU profile with 16 writers busy: 1.45 cores in all, 0.3 of it the
writers', 0.7 the world model's capture ingest. The 16 was chosen in Wave T1
with no measurement behind it. Raised to 32. If the store's single tape becomes
the limit, `after cell` time in a turn (2.0 s now) grows first.

Each event flush also asked corpusd for its ready list with the ten nearest
neighbours of up to 100 captures (4 to 14 s, 17 calls in 35 minutes) and used
only the captures. The flush now asks for the captures alone.

The first boot's last reading (01:46:34Z, 122 minutes): 222 stories opened from
956 searches, 152 new stories published, 75 an hour. Openings fell to about ten
an hour once the burst of the 45 new feeds was read, so supply is the limit again
when the queue of opened stories is written.
