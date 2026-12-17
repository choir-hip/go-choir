# Podcast feeds reported by accounts: Part 2 intake design (2026-12-17)

Standing: built | kind: happened | settled-by: internal/platform/podcast_account_feeds.go, internal/proxy/podcast_clips.go, internal/podcastworker/intake.go (2026-12-17)

Part 2 of [podcast-clips-2026-11-15.md](podcast-clips-2026-11-15.md) section
3.2, after the 2026-11-16 structural assessment
([podcast-clips-review-did-not-converge-structural-assessment-2026-11-16.md](../problems/podcast-clips-review-did-not-converge-structural-assessment-2026-11-16.md)).
Implementation: `internal/platform/podcast_account_feeds.go`,
`internal/platform/podcast_feeds.go`, `internal/platform/podcast.go`,
`internal/platform/podcast_handlers.go`, `internal/platform/guest_reach.go`;
worker merge and concurrent polling in `internal/podcastworker/`.

The split from Part 1 stays: the operator's featured feeds are the only public
feeds (clips, popular, and public transcripts of featured shows). An account's
own subscriptions are a private feed list the worker may poll and transcribe
for that account only; they never become public by count or by an account act.

## 1. What an account may cause, and what it costs to cause it

- **Signed-in account required.** `POST /internal/platform/podcast-feeds`
  accepts only the proxy's host-internal credential and a non-empty trusted
  `X-Authenticated-User` header (set by the proxy from the authenticated
  session/API key). Missing/empty user id answers 401 and writes nothing.
- **At most 50 feeds per account snapshot.** A request carrying more than 50
  entries is refused 400 whole before any write. Since every report is a full
  snapshot replace, an account's stored document holds at most 50 feeds.
- **At most 5,000 distinct non-featured account feeds platform-wide**
  (`podcastMaxAccountFeeds = 5000`, `ErrPodcastAccountFeedLimit`, HTTP 503 on
  refusal). The count is the number of keys in the `account_feeds` reverse
  index that are not in the operator's featured set, computed on the exact
  post-diff counts *before anything is written*. A refusal leaves zero new
  feed rows, zero new index entries, zero account-document changes and zero
  now-playing hints.
- **The operator's 1,000-feed featured cap is independent.** The global
  account cap counts only distinct non-featured account feeds. Operator
  `SetPodcastFeedsListed` (seed and operator marks) never consults the account
  cap, and an account following a featured feed costs no account-feed slot.
  Strangers can neither exhaust operator seed writes nor consume the featured
  cap.
- **Request validation.** The body is capped at **256 KiB**
  (`podcastAccountFeedsMaxBody`, enough for a valid 50-feed snapshot with
  maximum-length 2 KiB URLs, >100 KiB) and decoded strictly
  (`DisallowUnknownFields`, trailing JSON rejected). Each feed's `feed_url` is
  checked by `NormalizeFeedURL`/`checkPodcastURL` (http/https, no credentials,
  named public-looking host, no IP literal/localhost/.local/.internal, ports
  80/443 only, at most 2048 bytes); invalid items are skipped and never stored.
  Duplicate normalized spellings collapse to one entry (one route, one row,
  one follower count step). `title` is made one clean line and cut on a UTF-8
  rune boundary to at most 200 bytes. The answer is
  `{"ok":true,"feeds":N,"skipped":M}` where N is the accepted snapshot size
  and M the skipped input items. Zero feeds is a valid snapshot and clears the
  account's subscriptions.
- **Lenient optional `now_playing`.** A malformed optional hint (empty
  `episode_guid`, invalid `feed_url`/`audio_url`, non-80/443 port, IP literal,
  credentials, `.local`, over-long guid, or a feed not in the accepted snapshot
  and not featured) is ignored/dropped; the valid `feeds` snapshot still
  succeeds and is persisted, and no hint or feed row is created for it.
- **Write order and idempotent follower counts.** Each subscribed feed's
  followers are stored as a sorted, deduplicated set of 16-hex-char hashes
  (`sha256("podcast-follower:"+userID)[:16]`, never raw user IDs) in a keyed
  document `feed_followers:<norm>` (`FollowerHashes`); its length is the exact
  follower count written to `account_feeds[norm]`. `ReportPodcastFeeds` writes
  the follower sets, then the `account_feeds` counts, then the
  `account:<userID>` snapshot document (and collects 0-follower
  non-featured rows/indexes last). A crash between the counts and snapshot
  retries idempotently: adding an already-present hash is a no-op and removing
  an already-absent hash is a no-op, so counts never double-count or
  double-decrement and another account's still-followed feed is never
  collected.
- **Fetching cost.** The server stores URLs and never fetches a feed or an
  audio URL (including `now_playing.audio_url`). Only the operator's worker
  fetches, through the guarded dialer (including the `64:ff9b:1::/48` NAT64
  prefix refused, closing residual R13) and the per-feed 60 s deadline.
  Feed XML parsing is bounded and streaming: `maxFeedBytes = 4 MiB` read limit
  and `xml.Decoder.Token` decodes one item at a time, keeping at most the newest
  per-feed/50 items in memory (never unmarshaling the whole feed). Reaching
  the 4 MiB cap mid-stream returns the valid newest items already parsed with
  `err = nil` instead of discarding the feed. Episode
  admission is bounded per request (200) and the worker posts at most the newest
  3 items per feed (`--per-feed`); worker intake is two-phase and bounded (see
  section 9); transcription is bounded by the existing worker bounds
  (single-threaded tstt jobs, spool size and 1 GiB spool free-space floor,
  1 GiB file-size limit, per-episode audio/WAV cleanup). Feed URLs in worker
  logs are redacted (`scheme://host/path`; userinfo/query/fragment stripped) so
  tokenized private feed tokens never reach logs. The service VM is 6 vCPU /
  4608 MiB with `jobs = 5`, 4 GiB spool and `DefaultSpoolMinFree = 1 GiB`
  (`docs/reference/tstt.md`; worst-case simultaneous 180-minute episodes back
  off through `ErrLowDisk`, never fail an episode or risk host ENOSPC).

## 2. Unsubscribe, snapshot replace, and collection

- `POST /internal/platform/podcast-feeds` is a **full snapshot replace** of
  the account's subscription document. The server diffs old vs accepted
  normalized URLs: added URLs add the account's follower hash to each feed's
  `feed_followers:<norm>` set and removed URLs delete it (idempotently, so a
  crash retry never double-counts), then recomputes exact counts as the set
  length.
- **0-follower entries are deleted.** When a removed feed's follower set
  becomes empty its `account_feeds` index entry is removed; if the operator
  has not featured that feed, its `choir.podcast_feed` row and its per-feed
  episode index document `feed_eps:<norm>` are deleted too (`DeleteObject`).
  A featured feed keeps its operator row and episode index even at 0 account
  followers.
- Sending `{"feeds":[]}` (0 feeds) clears the snapshot, deletes the account's
  snapshot document when it becomes empty, and decrements/collects all
  zero-follower entries and their `feed_eps:<norm>` indexes.
- **Account purge.** `PurgeAccountData` calls
  `purgePodcastAccountFeeds(ctx, og, userID)` under `podcastFeedMu`: it removes
  the account's hash from each subscribed feed's `feed_followers:<norm>` set
  (idempotently: an already-absent hash is a no-op, so a retry never
  double-decrements another account's count), recomputes exact `account_feeds`
  counts, collects 0-follower non-featured feed rows and their
  `feed_eps:<norm>` indexes, removes `now_playing` hints owned by the account
  (`UserID`), and deletes `account:<userID>` so no raw/tokenized feed URLs
  remain. Other accounts' feeds, featured feeds and featured episode indexes
  are preserved; a second run with no account document is idempotent.
- The account snapshot document is stored by key (logical document
  `choir.podcast_account_feeds`, keyed by user ID) in the existing registered
  `choir.podcast_index` kind under key `account:<user_id>`; the reverse index
  is the same kind under key `account_feeds`, and each feed's follower hashes
  are the same kind under key `feed_followers:<norm>`. No new objectgraph kind
  is introduced, and no public or roster read scans account documents or
  exposes follower hashes.

## 3. Per-feed bounds

- Feed metadata: normalized URL keyed (two spellings are one feed), title at
  most 200 bytes one line; at most 50 feeds per account; 5,000 distinct
  non-featured account feeds globally.
- Stored/queued episodes: one episode per (normalized feed URL, guid);
  episode intake is at most 200 items per request; a poll posts at most 3
  newest items per feed. Each active feed has a keyed per-feed episode index
  document `feed_eps:<norm>` (in `choir.podcast_index`) holding its newest
  `podcastMaxEpisodesPerFeed = 50` episode IDs, updated in
  `RecordPodcastEpisodes` under `podcastFeedMu` and removed with a 0-follower
  non-featured feed. `ListPodcastEpisodes` reads all active feeds' index docs
  in one batched key lookup and fetches candidate episodes by key (initial 3
  per feed, lazy per-feed continuation under a bounded fetch budget), so a
  single noisy account recording >10,000 episodes or churning feeds cannot
  push featured feeds or other accounts' feeds out of a global newest-rows
  scan. Featured feeds that predate `feed_eps:<norm>` get a bounded legacy
  fallback scan (plus per-feed `feed_norm` metadata reads when the scan is
  full) that migrates their index and writes `feed_indexed: true` (even for an
  empty featured feed) so it is never re-scanned on later listings; only active
  feeds' episodes enter the queue.
- Transcripts: existing bounds unchanged (at most 40,000 segments, each at
  most 2,000 bytes, request body at most 6 MiB, all times bounded within the
  episode's duration).
- Downloads/audio: worker guarded client, 60 s feed deadline, 1 GiB file-size
  limit in the unit, spool and `DefaultSpoolMinFree = 1 GiB` free-space floor
  on the 4 GiB preallocated loop spool, audio deleted when an episode's
  transcription ends.
- `now_playing` priority hints: at most 1 hint per report; each hint carries the
  internal reporting `UserID` (never exposed on any public or operator route).
  A hint is recorded only if its normalized feed URL is in the account's
  accepted snapshot or is already operator-featured; it **never creates a feed
  row**. Active hints are capped at **at most 2 per account** (oldest hint for
  that account evicted) and **at most 1 per feed**, stored as `(feed, guid, at,
  user_id)` in the keyed `now_playing` index document, pruned after a 6-hour TTL
  (`podcastWantedTTL`), capped at 500 platform-wide (oldest dropped), and
  refreshed at most every 10 minutes to avoid write churn. `audio_url` is
  validated (leniently: bad optional hints dropped) but never fetched or stored.

## 4. Queue fairness and featured-only matcher scope

`ListPodcastEpisodes(needTranscript, since, limit[, featuredOnly])` includes
episodes whose normalized feed is featured or actively account-subscribed
(index count > 0), and excludes feeds no longer active. With the optional
`featuredOnly` flag (wired from `?scope=featured` on the operator listing and
passed by the worker's `Client.Episodes` for the public clip matcher) only
operator-featured feeds are candidates. Scheduling is deterministic and bounded:

1. **Now-playing hints first**, sorted by hint `At` newest first, round-robin
   across accounts (at most 2 active hints per account, 1 per feed), capped at
   **at most `max(1, limit/4)` slots** of the batch, so a flood of hints cannot
   fill the batch or starve another account.
2. **Featured feeds get a guaranteed share** of at least `ceil(limit/2)` of the
   batch. Any featured episodes already chosen in the now-playing phase count
   toward that share; the remainder is filled round-robin across featured
   feeds sorted by normalized URL (one episode per feed per cycle).
3. **Remaining slots round-robin across all active feeds** (subscribed then
   featured, sorted by normalized URL), one episode per feed per cycle,
   skipping already-selected episodes. Within each feed episodes are newest
   first; more of a feed's indexed candidates are loaded lazily by key when its
   queue empties.

`Service` carries in-memory rotating cursors (`podcastFeatCursor`,
`podcastSubCursor`) that rotate the featured and subscribed starting offsets
across successive `ListPodcastEpisodes` calls by the number of slots filled
from each stream, so lexicographically late feeds (including another
account's feed sorting after 50 attacker feeds) are visited across calls
rather than permanently starved. An empty featured feed writes
`feed_indexed: true` and is not re-scanned on later calls.

So one noisy subscribed feed (or one account's now-playing spam across 50
feeds) cannot starve the operator's featured feeds or another account's feeds,
while now-playing still gets bounded priority. The worker's episode listing
limit default was raised to 100 to keep `jobs = 5` decode slots saturated
across 200+ feeds.

## 5. How a followed show becomes featured

**Operator act only.** The only writer of `podcastIndexDoc.Featured` is
`SetPodcastFeedsListed` (`PUT .../operator/podcasts/feeds/listed`), called by
the operator's seed list or an operator mark. `ReportPodcastFeeds` never reads
or writes `meta.Featured`; bare subscriber counts never promote a feed. Two,
three, or a hundred accounts reporting the same feed leave it `class:
"subscribed"`, non-public: it has no public clips, is absent from
`podcast-popular`, and its transcript stays subscriber-only.

## 6. Private/tokenized feeds

- A non-featured feed (including a tokenized/paid feed URL) is never public:
  `ListPodcastClips`, `ListPodcastPopular`, `PutPodcastClips`, and
  `GetPodcastTranscriptFor`'s public branch stay strictly featured-only.
- `GetPodcastTranscriptFor(feed, guid, userID...)` (fed by the trusted
  `X-Authenticated-User` header on the internal transcript route) admits a
  transcript when the normalized `feed_url` is featured, **or** when the caller
  is an authenticated account whose own subscription snapshot document
  contains that normalized feed URL. Every other caller—anonymous or another
  signed-in account—gets 404 (`nil`), revealing neither the feed nor the
  episode. Unsubscribing removes that account's access.

## 7. What the public may learn of what accounts follow

Nothing about who follows what. `GET /internal/platform/podcast-popular`
remains featured-only and reports `subscribers: 0` (unchanged shape, no
k-anonymized counts until a k-anonymity rule is separately scored). The
operator worker roster `GET /internal/platform/operator/podcasts/feeds` is
paginated (`limit` default 200, max 500; `offset` default 0) and returns
`{"feeds":[{"feed_url","title","class"}],"next_offset":N,"has_more":bool}`
where `class` is `"featured"` or `"subscribed"`, deduplicated by normalized URL
with featured winning; it carries no user ID, account hash, subscriber count,
or account document. It is built from `meta.Featured` plus the single
`account_feeds` index document and batch-reads only the page's feed rows by key
(no 5,000 sequential reads); each page is bounded to a 1.5 MiB strict
encoded-JSON byte budget (measuring Go's 6-byte `\u0026` escaping of `&`) as
well as the entry limit, so every page stays well under the proxy's 4 MiB cap
even with 2 KiB `&`-heavy URLs. The worker's `Client.OperatorFeeds` pages
through all pages (limit 200, stopping on `has_more:false` or an empty page,
safety cap 200 pages; 404 on offset 0 still means an empty roster for rolling
deploy; a later page error/404 logs a warning and keeps the pages already
collected so the partial roster is still polled). `now_playing` hints are stored
only in the internal `now_playing` document (including their internal `UserID`)
and are never exposed by any route. Account snapshot documents and the
`account_feeds` reverse index are internal keyed documents and are never exposed
by public reads.

## 8. Public reads by key, never from newest rows

Unchanged for public data: the featured set is the `meta` index document, a
story's clips its `clips:<route>` index, and each featured feed's row is read
by its normalized feed key. Account feeds are read by key too: an account's
snapshot is one keyed document (`account:<user_id>`), the reverse index is the
`account_feeds` document, and the priority hints are the `now_playing`
document. Listing the worker's queue/roster filters active feed keys and
applies the fair scheduler; no public behaviour depends on a page of the
newest N rows.

## Wire contracts (for the proxy wiring)

- Internal corpusd routes (both `trustedInternalCaller` gated, registered in
  `internal/platform/guest_reach.go`):
  - `POST /internal/platform/podcast-feeds` (`PodcastAccountFeedsPath`):
    requires trusted `X-Authenticated-User` (401 when absent/empty); strict JSON
    body `{"feeds":[{"feed_url","title"}],"now_playing":{"feed_url",
    "episode_guid","audio_url"}}`, max 256 KiB; answers
    `{"ok":true,"feeds":N,"skipped":M}` (400 invalid, 503 account-feed cap);
    malformed optional `now_playing` is dropped, not refused.
  - `GET /internal/platform/operator/podcasts/feeds`
    (`PodcastOperatorFeedsPath`): accepts `limit` (default 200, max 500) and
    `offset` (default 0); each page is bounded to a 1.5 MiB encoded-JSON byte
    budget as well as the limit; answers
    `{"feeds":[{"feed_url","title","class"}],"next_offset":N,"has_more":bool}`;
    GET only, trusted internal caller only.
  - `GET /internal/platform/operator/podcasts/episodes` accepts
    `scope=featured` to restrict the listing to featured feeds (the public
    clip matcher and fingerprint repair's `Client.Episodes` pass it).
  - `GET /internal/platform/podcast-transcript?feed=...&guid=...` now reads
    trusted `X-Authenticated-User` and passes it as the optional account id.
- Proxy contract to wire in `internal/proxy/`:
  - `POST /api/platform/podcast-feeds`: require a signed-in account (session or
    API key; 401 when signed out), forward to `PodcastAccountFeedsPath` with
    `X-Authenticated-User: <user id>` (stripping any client-supplied value),
    preserving the body and JSON content type. Expected statuses pass through
    (200/400/401/503).
  - `GET /api/platform/operator/podcasts/feeds`: add to the operator podcast
    route table (GET -> `PodcastOperatorFeedsPath`), gated by
    `authorizePlatformOperator` like the other operator podcast routes; for the
    worker's narrow `operator:podcasts` API-key scope decide it in
    `podcastWorkerKeyRoutes` (worker `Client.OperatorFeeds` calls
    `/api/platform/operator/podcasts/feeds` and treats 404 as absent for
    rolling-deploy compatibility).
  - `GET /api/platform/podcast-transcript`: forward the authenticated account
    id in `X-Authenticated-User` to corpusd's `PodcastTranscriptPath` (in
    addition to forwarding only `feed` and `guid`), so subscriber-only
    transcripts reach the right account while other accounts get 404.

## 9. Worker intake hardening and async Serve (2026-12-17 review round 1)

- **Two-phase bounded, rotating intake** (`internal/podcastworker/intake.go`):
  - **Phase 1 (seed + featured):** fetched first with concurrency 8 under a
    bounded overall deadline `featuredIntakeBudget = 4 * time.Minute`, posting
    whatever completed even if the deadline fires (completed results are never
    discarded on `ctx.Err()`; partial posting uses `context.WithoutCancel(phaseCtx)`
    with a 30 s timeout).
  - **Phase 2 (subscribed-only):** at most `subscribedFeedsPerCycle = 80`
    subscribed-only feeds per cycle, selected by a rotating cursor carried by
    `IntakeRunner` across cycles (so all subscribed feeds are covered over
    successive cycles), fetched with concurrency 4 and deadline
    `subscribedIntakeBudget = 3 * time.Minute`, posting whatever completed
    with the same detached `context.WithoutCancel(phaseCtx)` + 30 s post
    timeout.
  - Feed URLs in intake/merge logs are redacted with `redactURLForLog`
    (`scheme://host/path`; userinfo, query and fragment stripped) and fetch
    errors have the raw URL replaced, so tokenized private feed URLs never land
    in logs.
- **Serve background intake** (`internal/podcastworker/serve.go`):
  `cfg.Intake` runs in a single-flight background goroutine (`intakeRunning`
  under the loop mutex, tracked on `wg` for shutdown); slow/tarpit intake never
  blocks `PendingEpisodes` polling or transcription dispatch, and shutdown
  waits for an in-flight intake goroutine to exit on `ctx.Done()` (no leaks
  under `-race`).
- **Streaming XML parser** (`internal/podcastworker/feed.go`): `maxFeedBytes`
  is 4 MiB (read through an `io.LimitedReader`); `ParseFeed` uses
  `xml.Decoder.Token` (`Strict=false`), decoding each `<item>` one at a time
  and keeping only the newest `perFeed` valid items (default cap 50), so a
  multi-MB feed with thousands of items never unmarshals the entire list into
  memory. When the 4 MiB cap is reached mid-stream and valid items were already
  parsed, `ParseFeed` returns those newest items with `err = nil` instead of
  discarding the feed.
- **Spool reserve** (`internal/podcastworker/spool.go`):
  `DefaultSpoolMinFree = 1 GiB` (one worst-case 180-minute job) on the
  dedicated 4 GiB preallocated loop spool; `docs/reference/tstt.md` records
  the 6 vCPU / 4608 MiB VM sizing (`jobs = 5`, decode 2550/2900 MiB, feeds
  1024 MiB, 684 MiB headroom) and the worst-case `ErrLowDisk` back-off.

## Mutation class and rollback

Orange (platform runtime routes and reads): rollback reverts the platform
files, worker merge/concurrency, feed config and Nix scaling; stored
`choir.podcast_index` account/account_feeds/now_playing documents become inert
without the routes. No red surface (auth, tape, gateway, checkpoints,
acceptance, deploy routing) is changed here; the proxy wiring is a separate
orange change.
