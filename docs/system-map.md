# The system map: what runs today

Standing: governing | kind: exists | settled-by: CLAUDE.md Product, owner 2026-11-22: 'each compaction you lose context on the complex system'; 2026-12-25 corrections settled by docs/current-architecture.md

**2026-12-25 correction — the body below is the 2026-11-22 map and is stale
where it disagrees with [current-architecture.md](current-architecture.md),
which is now the live one-page "what exists today".** Facts that changed since
2026-11-22 include: two hosts (Node B home, Node A site running computers via
the home seam) plus service VMs; Autoradio 1 is released on the App Store (v1.1,
2026-12-21); Android has arm64 and armv7 lab builds. Exact 2 remains the
shared client baseline across Web, iOS and Android (owner 2026-12-27).
The adapter preview is parked. [K26](definitions/choir-exact-mobile-and-release-2026-12-27.md) actively builds the clean replacement in `mobile/Autoradio3`. Apple released 1.2 build 520275 on December 28. `choir.news` is the Svelte
landing with `/exact/` Exact Web (sign-in, files, landing embed, Autoradio
section) and `/pub/texture/...` server HTML; the Paper has a P0 health gate
(`scripts/check-live-paper-health`) and a single Capture Router; podcast
transcripts cover ~5,580 episodes across 500 feeds with dual-node workers
and 1,874 clips; `choir.texture_doc.v2` and
`BlockTransclusion` 3.0.0 are live, v4 is specified; research/texture RLMs gain
vision (`choir.ViewImage`) in K25; Kobo and compute credits are parked. Use
[current-architecture.md](current-architecture.md) and
[choir-work-plan-2026-12-25.md](design/choir-work-plan-2026-12-25.md) for live
state and the active plan; keep the body below as the 2026-11-22 map until a
full rewrite replaces it.

Facts read 2026-11-22 (the paper's store measured 2026-11-23). Numbers in
brackets are the map each fact comes from, [1] to [8]; [CL] is CLAUDE.md,
[CH] is docs/changes.md, [D4] is draft 4 of the first design. A fact marked
"later" supersedes the map it sits beside.

The product is the automatic computer: one persistent computer per owner
that is meant to change its own software under supervision [CL]. What runs
in production is two hosts since 2026-12-05: Node B is home (choir.news:
the web edge, the database, the stores, the gateway) and Node A is a site
that runs computers on home's signed instructions, five of them. The
paper is on Node B: it ran on Node A for a day from 2026-12-06 and
published nothing there, because a site's relay does not yet carry its
publish routes (`docs/current-architecture.md`, sites and placements; the count of four in [1] is of 2026-11-22). The one that
matters is "the paper": a
computer that polls about 250 sources and publishes cited English news
stories with no human in the loop [4]. The phone app (Autoradio) reads that
paper aloud; it is on one phone as a second, side-by-side install and is
not released [6][CH].

## 1. The system in one page

### Parts

- One host, Node B. Caddy takes 80/443 and sends `/auth/*` to auth (:8081),
  `/api/*` and the rest to proxy (:8082), `/health/*` to gateway (:8084)
  [1]. It refuses `/provider/*` and `/internal/*` [7].
- vmctl keeps `sites` (the row holding the `home` role is home: `node-b` today;
  nothing else says which site is home) and `placements` (every computer on
  `node-b` at epoch 1) in `control` and starts a computer only if its
  placement names this host. The proxy reads them (station P3) to route a
  request to the placed site and to hold requests while a computer moves;
  every computer is on `node-b`, so nothing is routed away yet
  (`design/multi-host-2026-12-02.md`). corpusd and the gateway read them too
  and refuse a writer started under a lower epoch: its tape head, its key
  request and its model call (station P2, the epoch fence).
- The home seam (station N2, built, not deployed): a WireGuard tunnel between
  the hosts (`wg-choir`, 10.66.0.1 home, 10.66.0.2 site), the **ingress** on
  Node B (the tunnel address, ports 18082, 18083, 18084, 18086, 18087) and
  the **relay** a site runs (127.0.0.1 at 8082, 8083, 8084, 8086, 8087, where
  the per-tap NAT already sends a guest's calls). The relay signs each call
  with the site key; the ingress admits it only for an `active` site whose
  enrolled key signed it, relays only the listed routes, and forwards from the tunnel
  address, never from loopback. The tunnel is classical-only until the optional
  preshared key is placed on both hosts (Q1, `scripts/choir-seam-psk`; a mismatch
  means no handshake, which `go-choir-tunnel-handshake-check` reports). Node B's own guests are untouched. A relayed guest is a guest to the home
  services as the pair (site, address) (station R1, `internal/guestident`):
  believed only from the ingress's tunnel address, bound to a computer only
  while its placement serves that site, and the ingress relays only the routes
  of `internal/siterelay/routes.go`. A computer on a site publishes through home: the proxy reads
  its document through the signed forward to that computer (2026-12-07). The
  owner's own publish, opinion, proposal, package release and the paper's
  expand ask read a computer on a site the same way, and the site's forward
  passes the computer binding (`X-Authenticated-Computer`) only as the signed
  computer (2026-12-10, built, not deployed). So do the owner's
  self-development, lifecycle and producer-report acts and the operator's
  reads (`ownerActRoute`; `urlOnly` is gone). Only the operator's writes and
  planned restart still refuse a computer on a site (node_differences in the
  durable-hosts definition).
- Host services: auth (passkeys, sessions, API keys), proxy (the one public
  API gate), vmctl (:8083, computer lifecycle), gateway (:8084, the only
  path to model providers; guests hold no keys), corpusd (:8086, the
  Autopaper object graph and platform store), maild (:8087), checkpointd (a
  timer, not a daemon), PostgreSQL 17 with databases `control` and `graph`
  [1][3][7].
- A computer is a Firecracker microVM plus its own data image holding
  `state.db` (SQLite). Its identity (`computer-<hex>`) is stable; the VM is
  replaceable [1]. The guest runs `cmd/autoputer`: the agent runtime, the
  desks, the web app's server side [3]. Service VMs (`service-<name>`) run on
  both `site` (`node-a`) and `home` (`node-b`, station S5b, built 2026-12-16,
  not deployed) with optional inbound HTTP ingress (`httpIngress`: default-deny
  tap admitting only the declared `guestPort`, host loopback forwarder on
  `127.0.0.1:<hostPort>`, and automatic Caddy virtual host when `publicHost` is
  set).
- Desks are model agents: management, Texture, research (with two child
  roles), engineering, plus the `autoradio` package desk (a manifest and two
  routes, no cell) [3]. A desk wakes on a record or deadline, gets one model
  turn, and writes a short Go "cell" that stages intents; the host runs the
  cell confined, then commits what it staged [3].
- The tape is the computer's hash-chained event log; `state.db` is a
  rebuildable projection of it. The host keeps tape segments on disk and
  heads and receipts in Postgres [2]. Sealed `tape-seg` files older than 7 days (the pass runs every four hours)
  are cold-tiered to S3 (`choir-cold/tape-seg/<computer>/<seg>`, encrypted as
  sealed on disk) with local `.idx` + `.tiered.json` sidecars and a bounded
  1 GiB LRU read-through cache in corpusd (K11 D3a, deployed & proved live on
  staging 2026-12-17: 5,066 segments = 136.43 GB tiered).
  Capture bodies older than 7 days follow the same path with no sidecar
  (`choir-cold/capture-bodies/<2 hex>/<sha256>`, 512 MiB read-through cache,
  `capture_bodies` on corpusd `/health`; K11 D3b, deployed & proved live on
  staging 2026-12-17): a body missing from `capture-bodies/` is not
  necessarily lost.
  Aged `projection_batch_recorded` receipts below a computer's oldest named
  snapshot root are archived to S3 (`choir-cold/receipts/<computer>/seq-<min>-<max>.jsonl.gz`,
  tracked in `computer_event_receipt_archives`) and deleted from the hot
  `computer_event_append_receipts` table; genesis, other event kinds and
  everything from the oldest named root up stay (K11 D3c, deployed & proved
  live on staging 2026-12-17: 16.35M rows archived, table compacted 30 GB to
  4.0 GB; `choir-cold-tier rehydrate-receipts` undoes it).
  Restore points (snapshot roots) past a computer's newest two are copied to
  S3 (`choir-cold/snapshot-roots/<computer>/<root>/<n>.tar`, tracked in
  `computer_snapshot_root_archives` and `_packs`), read back by corpusd when a
  restore asks, and hidden when their root goes (built 2026-12-24, not proved live;
  the local copies still stay).

### One thing through the system: a source to a spoken sentence

1. A source (253 registry rows: 179 rss, 73 telegram, 1 gdelt, plus
   owner-added feeds) is a chain of durable `source_poll_due` wakes, one per
   source. Default 15 minutes; failures double the wait up to 24 h [4].
2. The poll fetches and parses the feed, fetches the article (2 MiB cap) and
   stores a capture: bodies on the host, one object row, a text index, a
   256-dim vector [4]. Research's own web reads are captures too, and were
   65% of 72,993 captures in the week of 11-15 [4].
3. The event layer joins captures to world events with one Jev call [4]. The
   per-poll intake label job is deleted (WM11, `b22cb0f3f`, deployed
   2026-12-23).
4. One arrival record per poll names its captures. Since `bcca62ac9`
   (2026-12-22) one deterministic Capture Router (`capture_router.go`, fed by
   the event layer) decides for each touched event to attach quietly, feed a
   story, open one (two or more independent origins), search once for a second
   source, or park, and records a forecast before acting. The event layer's
   call also asks which recent story already reports each capture's incident;
   a matched event is fed or attached there, never opened again. No intake management
   task is minted on a live arrival; Texture is woken with the held passages in
   its own lane. `choir.Delegate` refuses intake and no queued intake task
   starts (`c7eacfe5f`); the live sweep closed all 1,508 retired intake tasks,
   and WM11 deleted the legacy routers. The one search for a second source
   runs on 12 workers off the router guard (`9d6372feb`, `f009643a5`); an
   event led only by social posts gets one search that must find two outlets. On `09668398b`, 79
   minutes of serving gave 454 captures, 323 events routed, 40 of 40 searches
   finding a source and 22 distinct stories published (16.7 an hour). Check
   completed flushes as well as guest health
   ([delivery mission](definitions/choir-delivery-and-paper-substrate-2026-12-22.md)).
5. Texture, the sole writer of a story, writes a revision and ends the turn
   with Done, Wait, or a Cast to research [4][3].
6. Research starts from the paper's graph (a host-built digest of up to 40
   held pages, then the web), returns a Report with claims and gaps, and
   wakes Texture again. Each new citation is judged by Jev [4].
7. Publish gate, per revision: held if there is a private embed, no cited
   source, fewer than 2 distinct outlets, no headline, under 100 words
   (once), not English, or the disclosure gate refuses. A hold is not a
   drop; the next passing revision publishes [4].
8. A host timer runs `corpusd front-importance` every 10 minutes: Jev classifies
   promo and 10 yes/no sections (subjective 1–10 importance is retired in favor
   of multi-horizon prominence forecasts). `GET /api/platform/publications/front`
   lists stories newest first, with no sign-in [4][7].
9. The phone fetches the front page with the owner's key, keeps it offline,
   and POSTs `/api/autoradio/programme`; the answer's entries go at the end
   of the run sheet. Shared code hands the native deck up to 12 held
   entries (spoken text or an audio url); the deck plays them, speaks with
   an on-device voice, and keeps playing while shared code is frozen [6].
10. A hands-free voice turn: mic, voice-activity check, recogniser (the
    best listening models on the phone from the model list, Silero and
    Fluid Speech Pro (8 GB phones and up) or Mini with Parakeet live words; Apple's recogniser and the
    energy detector until they are downloaded), turn policy, then plain-word queue commands (no model) or a first answer
    from an on-device model and a streamed `POST /api/autoradio/turns`
    (queue plus 40 candidate stories), spoken sentence by sentence [6].
    On `lane/ask-search` (not deployed) the turn first searches the paper
    for the words (one public read, keyword plus vector) and adds the top
    10 stories to what the model sees; on main it sees 40 titles only.

Cost of steps 1 to 8 on 2026-11-22: about 9.3 model calls per capture
judged, about 23 per story woken, 31.2 per publish [3] or 58 per distinct
story published [4] (different denominators). One window (20:30 to 00:00Z):
4,069 calls for 438 captures [4].

### One change: a commit to a computer

1. Push to main. `ci.yml` (about 25 to 30 jobs) plans, runs gates and Go
   shards, then `deploy-impact` classifies the commit [1][8].
2. `deploy-staging` runs `node-b-ci-gate deploy`, then
   `.github/scripts/node-b-ci-deploy` as root on Node B: the commit must
   descend from the gate floor; disk preflight (50 GiB free by default, lowered from 60 on 2026-12-03 as a bridge; the host disk alarm and forecast still warn at 60 on Node B, and the shared host disk alarm warns a site at 120 GiB over its 953 GiB root);
   build the NixOS closure and guest images; switch; install the frontend
   and host services; restart selected services [1].
3. Deploy refresh: vmctl asks each active guest to write its own
   planned-restart marker and restart. A busy guest answers 409 and is
   retried by a sweep [1].
4. Ring walk (`internal/vmctl/ring_walk.go`): R0 the drill computer, R1 the
   class test, R2 the owner's computer, R3 everyone else, R4 public
   platform, R5 the paper last. Computers outside the open ring stay pinned
   to the last release that finished a walk. Four guards (readiness,
   appender wedge, boot success, crash restart) pin back on a breach [1].
   A computer placed on a site is read from its site (guest `/health`
   included), never woken or refreshed by the walk, and a rollback cannot
   return it. On 2026-12-22 a walk with d@e (on node-a) completed and the
   rollback baseline moved from a 2026-12-07 release to `e1d4d29e8`, and by
   01:28Z on 12-23 to `6d7410ff0` [K23].
5. A `Ring-Expedite:` trailer or a touched protected path skips the soak
   floors; the guards stay [1][CL].
6. Boot: a fresh marker (under 15 min) with the same work-state epoch
   resumes work once; anything else is a crash boot and open work is closed
   "interrupted by a restart" [1].
7. Self-development is a second route, per computer (section 6); almost
   no change goes that way today [5].

## 2. Computers, host and deploy [1]

A computer is owned by an `ownerships.json` row. vmctl owns lifecycle:
boot, hibernate (10 min idle, 2 min sweep), wake, remove. A wake resumes
the snapshot only if floor digest, security epoch (128) and ABI match and
the release is inside a 168 h window; else a cold boot. Start is refused
under a 32 GiB disk floor or when memory admission fails; "make room"
hibernates up to 3 idle computers. A computer made for a new account is
4 GiB (recorded as `mem_size_mib`; older computers keep theirs). A public sign-up is the free tier and
gets no computer (K21 O1, built on a lane, not deployed: `users.computer_entitled
= 0`; the proxy refuses `403 cloud_computer_not_entitled` before vmctl can create
one; an account that has a computer is never refused; every account that existed
before the column reads entitled). An operator entitles an account with
`auth computer-entitlement grant`, which asks the host's room first: the host can
hold one more computer when free disk over a 100 GiB reserve, less the gap to 2 GiB
for each computer that holds less (image and memory snapshot, as exact bytes on
disk, btrfs compression seen; anything not exactly measured counts 0), is at least
2 GiB. An account with no computer holds nothing (owner, 2026-11-24). The auth
service decides it from its own `statfs` and the file vmctl writes every 30 s, and
refuses a grant when either is missing or stale, or when no plan is configured
(`internal/hostroom`). Before K21 O1 this closed sign-up itself. The public Pulse
says only open, closed or no reading; the figures are on the platform operator's
`/api/platform/operator/capacity`. The 2 GiB is what a real user's computer takes
(owner: 0.5 to 2 GB; the owner's own are 12 to 87 GB). No account is exempt from
the room.

Key paths: `internal/vmctl/`, `internal/vmmanager/`, `internal/proxy/`,
`internal/auth/`, `nix/choir-home.nix` (home's services; `nix/node-b.nix` is the
machine), `.github/scripts/node-b-ci-deploy`.

Account deletion (built on `lane/account-delete`, not deployed, 2026-11-24): the
auth service holds a `account_deletions` record per account that asked, and a
loop in the auth process (`internal/accountpurge`) holds its computer stopped
and, after 72 hours, purges through vmctl, corpusd, maild and the gateway. Read
`docs/changes.md` (2026-11-24) before saying what a deleted account leaves.
The App Review account is protected at request and purge time; a bad configured
reviewer identity pauses deletion (`docs/ship/demo-account.md`). An ordinary
account does not need to have created a computer to use deletion.

Numbers: ring-walk history has 380 walks started, 292 complete, 2 rolled
back; 294 `expedited` events (77%) [1]. 267 files in `deploy-failures/`,
unclassified [1]. Node B disk: 160 G free of 476 G (66% used) on 11-23 [1].

The witness (station C1; defined, not deployed): a small arm64 NixOS definition
in its own flake (`witness/`, outside the guest digests) for a rented machine
outside both servers: a prober and a chained, append-only record; no Choir service, no
traffic, no signing key, no copy of the data (a receiver is not built, owner
decision D9). No such machine runs it yet; a failed look mails no one.
`docs/reference/WITNESS.md`.

Not true, though a reader would assume it:
- "Automatic rollback" is true for guest releases (the ring walk), not for
  host services or the frontend; those keep `*-previous` directories only
  [1].
- The host does not write the planned-restart marker; the guest does, at
  vmctl's request [1].
- CLAUDE.md's "deploys refresh idle computers" omits the ring walk, which
  decides what a deploy may touch [1]. At home and on the sites a
  computer whose guest content the deploy did not change is left running on
  its older image and commit (`content_digest`, 2026-12-24).

## 3. The store, tape and snapshots [2]

On 2026-12-22 the Paper guest's `state.db` measured 99.46 GiB (94.7% of
guest files). Its volume was 88.72% used, 1.61 GiB below the 90% gate.
`actor_wake_outbox` held 768,990 rows. Their share of bytes is unknown.
Vacuum now runs between retirement batches (`256391c14`); the volume read
86.5% used at 01:28Z on 12-23 and 86.2% at 09:49Z, still above the 85% warning.
Three tape-safe shrinks followed on 12-23: delivered wake rows older than 7 days
retire (`1eca905b4`, K23-A; 110,000+ seen live), new revisions carry a
`source_set` marker instead of `choir.source_ref` rows (`8f43d45c0`,
`09668398b`, K23-B1), and verified historical source rows retire (`14d829f50`,
K23-B2; deployed, but its first observed drain retired nothing: every row was
spared for a `created_at` that differs from its revision's; fix built).

Each computer has one `state.db`. Writes go through the appender
(`internal/computerevent/appender.go`): pin the payload on the host,
stage local rows, compare-and-swap the head on corpusd, verify the receipt,
finalize. If the projection head differs from the host head the append
refuses. A snapshot producer asks every 10 minutes whether one is due (a
tail of 540,000 events, 7 days, or a replay estimate over 4 minutes); a
snapshot is cut into 4 MiB chunks, sealed and uploaded, and bounds a
rebuild's replay to at most 720,000 tail events, only while its captures
succeed. A capture streams the pages of one read transaction to the host and
writes no copy of the store on the guest's disk (2026-12-08, built, not
deployed); it needs 4 GiB free, not the store's size. Until that deploys, a
store over about half its volume can never be copied, and the paper's has not
been since 2026-11-26. Snapshot currency is alarmed (2026-12-08): corpusd
`/health` `snapshots_overdue` (tail over 630,000), `snapshots_unrecoverable`
(over 720,000) and `snapshots_ahead`, and the unit
`go-choir-snapshot-currency` fails on any of the three.

Key paths: `internal/store/`, `internal/computerevent/`,
`internal/snapshot/`, `internal/agentcore/snapshot_producer.go`,
`internal/recoveryplan/`, `internal/tapestore/`, `internal/platform/`.

Numbers, the paper [2]; store composition is later [CH]:
- Store 49.7 GiB on 2026-11-23, growing about 2 GiB a day [2][CH]. Of it,
  29.4 GiB is stored values: object bodies 15.7, run memory 7.3 (2.4 older
  than a week), headers 5.6; about 20 GiB is index and page overhead of 8
  million small objects. Superseded objects 0; duplicates 0.24 GiB [CH].
  This replaces map 2's "36 GiB unattributed".
- Host also holds 89 GiB tape, 34 GiB snapshot chunks, 41 GiB Postgres (28
  GiB receipt table, about 12 live), 41 GiB capture bodies [2].
- Capture of 2026-11-22: 51.3 GiB, 66 min (copy 7 min, whole-store witness
  55 min, upload 4 min); 79% of chunks new a day later [2].
  That was the copying capture. The streaming one has no witness phase and
  no copy; its pin lasts the whole stream, estimated at about 4 minutes at
  51 GiB, not measured [2].
- Recovery proved only on the drill account: lost-disk rebuild 2026-10-30
  (1,007 of 1,007 files); in-place rematerialize 2026-11-15, witness
  matched, 283 s; its store is about 1.1 GB [2].

Not true, though a reader would assume it:
- The capture writes the page-digest (v2) record since 2026-12-08 (built on
  a lane, not deployed; until it is, the deployed capture still copies the
  store to a scratch file and writes v1). The reader landed in `9e3e2060f`;
  version 1 records still restore [2][CH].
- A build older than `2bbcad7b0` must never run on a store written after 2026-12-09T10:17Z (the writers `3fc63e1d8` and `c169923a0` deployed together). The batched run-memory reader (`b30b2d756`) and the source-set reader (`2bbcad7b0`) landed in one release, deployed 2026-12-09T05:28Z, so a deployed build has both or neither. With neither, a marked Texture revision reads as having no sources, silently, and a batched run-memory op is refused at validate: the guest dies at boot, but only on a path that replays the tape (snapshot restore, `RecoverPrepared`, fork or candidate replay, rematerialize); a normal boot from a caught-up store may not replay and so may refuse nothing. No store floor separates the builds: every build from `2f0e5639d` on declares store epoch 7 (`internal/storeschema/schema.go`) and the floors written are 2, 4, 5 and 6. There is no fence today [2].
- There is no "superseded versions" history in the guest store; a rewrite
  overwrites the row [2]. The reading found 0 superseded objects [CH].
- The weekly layout compaction trigger is deleted (`06c49c1b8`); compaction
  runs only for free pages over 10% or 2 GiB, or when forced [2][CH].

## 4. The agent runtime and desks [3]

The dispatcher (`internal/actor/dispatcher.go`) reads the tape for due
wakes and runs one serial, epoch-fenced activation per agent. 12 shared
slots; a lane for sources and one for the engineering admission mailbox.
A desk's only tool is `desk_go_eval`; verbs in the cell stage intents in a
tray and the reducer (`internal/agentcore/rlm_reduce.go`) commits the tray
atomically. A failed cell commits nothing. Texture alone advances a
revision head (`store.ApplyTextureTurn`). Each data kind has one custodian,
checked at load (`internal/objectgraph/custody.go`).

A research cell holds the corpus as values (2026-11-24, lane `corpus-repl`, not
yet deployed): `choir.CorpusCaptures`, `CorpusTexts`, `CorpusNear` and
`CorpusEdges` under grant `corpus.read` (research only, not its web child), no
generative call (a text query is one embedding); see
`docs/reference/CORPUS-REPL.md`.

A desk's cell can be joined by id from the tape (2026-12-09, lane
`k7-desk-programs`, built, not deployed): `loop.progress` carries
`tool_call_ids` and `prompt_version`, `desk.cell` carries `call_id`, and the
system prompt text is one `choir.system_prompt` object per distinct hash
(`system_sha256`), written once, never retired. "Kept" is not "usable for
training": the serving model of each call is on its `loop.progress` line.
No route reads the tape for these yet; request messages and tool definitions
are still only counts.

Key paths: `internal/deskmanifest/manifest.go`, `internal/actor/`,
`internal/actorruntime/handler.go`, `internal/agentcore/tool_profiles.go`,
`internal/agentcore/rlm_reduce.go`, `internal/yaegikernel/`,
`internal/modelcatalog/catalog.go`, `internal/gateway/`.

Numbers: 3 h window on 11-22: management_task 393 calls, management 93,
texture 1,187, research 1,220 [3]. 637 Jev calls in 3 h; 0 upstream 429s in
24 h [3]. Wake waits up to 2m47s seen with slots 12/12 and 33 agents due;
one research wake waited 15m39s [3]. Management task wake carries 26 to 40
queued `cell_terminal_deadline` wakes [3]. Models: `devin/swe-2-flash`
carried 1130 of 1173 research calls and 1072 of 1177 texture calls; its
catalog entry said free until 2026-12-04 and used one person's session [3].
It was removed on 2026-12-10.

Not true, though a reader would assume it:
- "Every desk is a package desk registered the same way" is not built: five
  system desks are a Go table; `required.json` holds only `autoradio` [3].
- "Desks talk only through records" does not hold: Research, Feed, Decline,
  Delegate and host-minted arrival Casts are direct host actions [3].
- Engineering made no model call in 24 h [3]. Mail desk: no call seen [3].
- The act gate and trust stroke enforce only third-party app desks; none
  exists [3].
- Management has two live control planes: records and the older
  coagent-packet lifecycle; the share each carries is unknown [3].
- **Owner direction 2026-12-20 (not built):** desks (custodian RLMs) and
  beats/sub-beats (scoped editorial RLMs) share one recursive Go RLM + Yaegi
  substrate; the existing cell-based runtime (`desk_go_eval`, `rlm_reduce.go`)
  is the base to double down on. See
  [big-picture.md](big-picture.md#architectural-principles-owner-2026-12-20).

## 5. The Autopaper pipeline [4]

The flow is in section 1. Corpus search is FTS5 text plus pgvector plus
graph rank; vectors: 38,519 stories and 250,822 captures, none pending [4]. As of 2026-12-24, the vector worker's story sweep
runs on a fresh process, hourly, or when the publication/version mark changes;
the capture sweep runs every pass even if the story mark cannot be read. The
story predicate's policy `OFFSET 0` fence also gives vector search,
related-story and corpus story queries the indexed probe plan.
`choir.publication` lookups by `source_doc_id` and `merged_into` use the
`og_lookup_field_keys` rows once that field's backfill switches it live, and
the JSON comparison before then; the page backfill reads `og_objects_pkey`
without locking matching rows and locks only missing or wrong rows. **As of
2026-12-25 (built, not deployed):** `vec_takes`, `vec_podcast_passages` and
`vec_podcast_clips` sit beside the story and capture tables (halfvec(256),
HNSW, their own advisory locks): takes one vector per live non-drill take,
podcast transcripts cut on segment boundaries, clips one vector each; public
owner-mode Textures get story vectors under the Autopaper owner allowlist;
default reads (search, related, ask) stay auto|opinion through the shared
predicate, v2 bodies embed only their public projection, and delete/yank
sweeps and account purge remove the derived rows. A new take, transcript,
clip or published version is named to the worker and embedded by a fast step,
with named captures/stories served between every batch of four; podcast
backfill is newest first from cheap id/kind gaps and can also arrive by the
operator export route (`GET /internal/platform/vectors/podcast-export`) into
the import (`podcast_passage`, `podcast_clip`). `GET
/internal/platform/vectors/status` and `scripts/status-vectors` report
eligible, embedded, refused, gap, coverage, freshness and fast-step versus
backfill counts per table.
Entities: 78 export lines in 3.6 h, a hand read found 29% not entities and
24% duplicates [4]. Publishing: about 40 publishes an hour; in 3.6 h there
were 144 publishes of 70 stories and 173 holds, about 84 of them for fewer
than 2 outlets [4]. Intake: 63 of 121 flushes held one capture [4].

Attribution of a capture to its source and publisher (G2a, landed in main
7a04185c2 on 2026-12-09; proved on the drill account at 15:04Z; the paper's own
counts are not yet read): a new capture writes a resolution object (what the host
computed from the guest's address and source id), source and publisher nodes
per owner, and the edges `relayed_by` and `published_by`; the write can never
fail or slow the capture. A capture written before it, or one whose attribution
write failed, reads "not attributed", which is not "unknown" (an address with no
key). Nothing here counts toward any score.

Event identity on the host (G1 step 1b, landed in main 7a04185c2 on 2026-12-09,
unproved on staging): corpusd
has the export and read routes `/internal/platform/graph-events` and
`.../read`, the kinds `choir.event_projection` and `choir.event_claim`, and the
owner scope of the neighbours route. No guest sends to them yet (step 2), so
the graph holds no event and an event's id still hashes the computer with its
opening capture on the guest; the host recomputes it with `internal/eventid`.
Corroboration reads "unavailable" until step 1c.

Key paths: `internal/agentcore/source_schedule.go`,
`event_layer.go`, `capture_router.go`,
`management_tasks.go`, `research_digest.go`, `story_publish.go`,
`story_publish_quality.go`; `internal/researchtools/poll_source.go`;
`internal/sources/registry.json`; `internal/platform/publication_front.go`;
`internal/frontimportance/`.

Where the paper track stands (2026-12-08; two drafted missions, nothing of
them built): the owner made the corpus graph primary and the paper a view of
it, so the order is (1) the newsroom's prerequisites, (2) the graph and trust,
(3) tokens and sources. (1) is
`docs/definitions/choir-autopaper-at-scale-2026-12-08.md`: run memory once a
turn (40% of the paper's tape writes), source references only when they change
(28 rows a revision) and retention as tape operations; the orchestrator
started builders in lanes `k7-run-memory`, `k7-source-refs` and `k7-retention`
on 2026-12-08; none had reported a commit when this was written.
(2) is `docs/archive/definitions/choir-learning-trust-2026-12-08.md` (superseded by K9 `docs/definitions/choir-world-machine-learning-engine-2026-12-16.md`): event identity
in the graph, then attribution edges and do-say scores. Today an event's id
hashes the computer's id with its opening capture (`event_layer.go:296`), so
a second paper computer would split events and duplicate stories; identity
(G1) and (1) come before it. (3) comes last. The two free models the owner
named: the vendor's docs say free-tier chat models "require OpenCode", and
no live call was made, so the owner's "test first" was not run; nothing is
wired. Devin is not a model provider since 2026-12-10: the paper ran on one
person's session, the vendor blocked the account on 2026-12-08
([record](problems/the-paper-ran-on-one-persons-devin-session-and-the-vendor-blocked-it-2026-12-08.md)),
and the pool member, the catalogue entries and the client are removed. The
free member iceman leads the default pool. Devin carried most of the paper's
calls until the block. After it they fell to the free fallbacks, then the
paid tail, and from about 2026-12-09 00:00Z mostly to iceman
([record](problems/the-paper-changed-models-silently-for-21-hours-2026-12-08.md));
where they land since the removal has not been measured.

Not true, though a reader would assume it:
- No durable record joins a capture's id to management's choice for it on main: the choice is a console line (about two hours kept). Lane `decision-record` (not deployed) writes one `choir.decision_record` row per capture and stage, read at `GET /api/decisions`.
- The redesign (subjects, mentions, predictions that name a subject) is a
  design only; its offline test failed all four kill lines (C192, false).
  Draft 4 says the hot path as drawn is not proved [4][D4].
- The old root desk is built and off (`SettingTextureRootDesk`, default
  false); later, the first design supersedes it and deletes it [4][D4][CH].
- No personal edition is computed; "My edition" is now the notebook's
  title [4].
- No story successor links exist; the "next" judgment was answered 0 times
  [4][CH]. Nothing matches an arriving capture to a prediction; nothing
  settles on expiry; Texture is never shown its score [4][D4].
- Graph-first research did not cut web searches (C191 false: 2.85 per run)
  [4][CH].
- The podcast worker runs only while a Mac session runs [4][7].

## 6. Self-development [5]

An owner request reaches Texture; management casts engineering; engineering
edits a copy of the source in a capsule (`internal/capsule`); `choir.Freeze`
builds a hash-addressed bundle (`internal/selfdev` operation, 13 states, one
open per computer); management Verifies; corpusd decides under policy
`reversible-selfdev-v1` from two ballots (management's guest-signed verdict
and a host build); the updater installs it. The owner's act is revert, or
reject before the decision. Pre-use approval was deleted 2026-11-06. The
paper is refused by rule (guest and corpusd, both) [5].

Key paths: `docs/design/selfdev-apply-and-revert-2026-11-06.md`,
`internal/selfdev/operations.go`, `internal/agentcore/freeze_candidate.go`,
`self_development_standing_consensus.go`,
`self_development_materializer.go`, `internal/platform/standing_consensus.go`,
`internal/updater/`.

Not true, though a reader would assume it:
- "Texture supervision" does not approve or pause a candidate; it shows the
  round and holds the Revert button [5]. The Revert button was never seen
  working in a deployed proof [5].
- Choir-in-Choir, fork and candidate VMs are not built [5].
- Default mode is `apply` for every non-platform computer with no row,
  including the owner's [5].
- This repo's own changes do not go through it: coding agents work in lanes,
  `scripts/land` and a push to main, with no capsule, Freeze or owner-act
  record. Bridge `scripts/selfdev-promote` last used 2026-10-26 [5].

## 7. The phone app [6]

Updated 2026-11-25: Autoradio ships one Exact app from `mobile/AutoradioLab`.
Shared TypeScript and Contract pages own the run sheet, queue, reader and
onboarding. The native modules handle the deck, voice, model execution and
remaining platform seams. See the [shipped package map](reference/exact/build-and-ship.md#which-packages-autoradio-actually-builds-2026-11-25).
The older Swift-heavy build and the Exact migration lanes in map [6] are
historical snapshots. Choir Desk v0, a shared Exact page over the campaign,
paper and plan, is on main (`b5328d527`), not seen on a device.

Build `473021` was archived from `16f04df4d` and submitted for App Review.
This confirms the store artifact's source, not what is installed on the
owner's phone. See the [submission checkpoint](ship/submission-checklist.md#submission-checkpoint--2026-11-25)
and [launch measurements](problems/radio-restore-empty-after-let-go-2026-11-25.md)
for the playback and Desk work that remains.

Android A0 (2026-11-26): current main built `news.choir.autoradio.lab.one`
version 1.0 and ran it on the physical Motorola. The signed-out Paper fetched
100 stories and a story opened; 39 native reads were substituted and 48
Apple-style extension calls failed. This proves the shared Android host and
build route, not feature parity. The package-first Kotlin `ExactExtension` now
serves `readerOpenExternal` and `web-page`; its APK compiled and installed, and
seat 1 accepted the repaired candidate `c1d29501e`. The physical WebView drill
now renders a source in-app, hands an HTTPS source to Chrome, closes cleanly and
survives force-stop/cold relaunch. The full external matrix, file/audio hand-off,
reader follow/aim, podcast clip location, Kotlin deck, auth, audio and voice are
still missing. Artifacts: `docs/evidence/android-a0-2026-11-26/`,
`docs/evidence/android-a3-web-view-2026-11-26/` and
`docs/evidence/android-package-seat1-*-2026-11-26.txt`. The checked journey and
native-call inventory is
[`docs/reference/AUTORADIO-ANDROID-PARITY.md`](reference/AUTORADIO-ANDROID-PARITY.md).

Android passkey trust (`internal/appids.AndroidPasskeyApps`, updated
2026-12-30): two canonical packages (`news.choir.autoradio` with Google Play
App Signing's three Quantum-ready hybrid + legacy certificates, and
`news.choir.autoradio.lab.one` with its A0 debug certificate), a public
two-statement `/.well-known/assetlinks.json`, and four accepted
`android:apk-key-hash:` origins in `AUTH_RP_ORIGINS`. Shared TypeScript owns
the auth view and the shared-only Android sign-out path; Apple keeps its native
voice-store wipe. Local tests pass; Play-installed device passkey verification
awaits deploy. The rerunnable harness is
`scripts/proofs/android-a1-account-boundary.py`.

Key paths: `mobile/AutoradioLab/app.ts`, `account.ts`, `account-state.ts`,
`radio-runtime.ts`, `radio-bridge.ts`, `mobile/AutoradioKit/`,
`internal/appids/`, `internal/proxy/assetlinks.go`,
`docs/reference/exact/deck.md`, `docs/reference/exact/passkeys.md`,
`scripts/check-autoradio-native-boundary`, `mobile/scripts/proof-real.sh`.

Not true, though a reader would assume it:
- Hands-free voice has never been spoken to on a device [6].
- On-device models: download state on the owner's phone is unknown [6].
- Tests passing on a fake host do not predict the real host (the round-11
  failure was a Keychain error no unit test could show) [6].
- **Owner direction 2026-12-20 (G1 and G2a built in this change; later slices not built):**
  retire the uniform card-stack metaphor for multi-dimensional content; G1 now
  gives Radio (`Up next ↔ Heard`), Paper views, Shows' five views and Reader
  article neighbours their own `GzhelAxis` + `AxisView` horizontal axes and
  retires the `PageDeck` global swipe, and the Simplex button opens the menu
  layer (`layer == "menu"`) with no Simplex mode or impulse. G2a now unfolds
  the prompt bar into the full-screen manual/voice chat surface
  (`layer == "chat"`) with attachments uploaded through computer Files,
  `/skill-macros` (`GET/POST /api/skills`, `POST /api/skills/import` over
  `internal/skillmacro`), dictation into the composer that never auto-sends,
  and the live-voice toggle; the learned reprompt (G2b), the local <2B plus
  cloud desk loop (G3: the server routes `/api/chat/targets|turns|threads` are
  built in a lane, with no client yet) and multi-agent and human Matrix chat
  (G4, via the built, not deployed `nix/services/matrix-*.nix` service VMs)
  are not built yet. See
  [current-architecture.md](current-architecture.md) for the Matrix row and
  [big-picture.md](big-picture.md#architectural-principles-owner-2026-12-20).

## 8. Web, APIs and surfaces [7]

A Svelte single-page desktop of 24 base packages, served by each owner's
computer from its own release; signed-out visitors get a small host shell
(`frontend-current`) and public pages (`/pub/texture/<slug>`, `/read`); at `/`
they see a landing page (a front page with a live prompt bar that asks the
published stories through `GET /api/platform/publications/ask`, no model call,
then the desktop below it).
A signed-out `GET /pub/texture/<slug>` is that shell with the story's canonical
link, OpenGraph tags and a `<noscript>` copy of the article written into it
(`internal/proxy/public_texture_page.go`). The Exact Web build has a static
route at `/exact/` beside the desktop (`internal/proxy/exact_web.go`);
`scripts/deploy-exact-web` installs a build there by hand, not on a platform
deploy (the live one carries `4359ebc64`: a multi-column Autopaper front page
by window width and the expanding Rothko transclusion fields of `34e126389`,
checked in a browser at 1440x900 on 2026-12-23). The same code has a route for an
Exact 3 build installed with `--site exact3`. Since M3.5, when `exact3-current/routes.json`
declares `"base": "/"`, the proxy serves Exact 3 directly at `/` (native Exact 3 Public
Landing Page when signed out; Exact 3 app when signed in) and `/pub/texture/*`, and
redirects `/exact3/*` `308` to `/*` (rolling back to a `"base": "/exact3/"` bundle restores
the legacy prefix atomically). The voice files are served under
`/mesm-tts/` and installed the same way by `scripts/deploy-mesm-tts`.
The proxy answers platform routes and forwards other `/api/*` to the
owner's computer with identity headers it alone sets. The `choir` CLI
(about 55 commands, also a stdio MCP server) drives the same API [7]. Since
`e1d4d29e8` (2026-12-22) it remembers a default computer (`choir use`, `choir
computers`).

Key paths: `internal/proxy/handlers.go`, `internal/apihandler/routes.go`,
`cmd/choir/commands.go`, `frontend/src/App.svelte`, `internal/maild/`,
`nix/choir-home.nix`.

Not true, though a reader would assume it:
- There is no web page that shows a run or trace; the routes and `choir
  trace` exist, the page does not [7]. `choir trace run <run_id>` (lane
  `trace-run`, not landed; [reference/TRACE-RUN.md](reference/TRACE-RUN.md))
  shows one run step by step on the client.
- Package publish and install have no deployed proof I could find [7].
- Public routes (front, search, resolve) have no rate limit in the proxy or
  Caddy [7].
- `routekinds.Gate` counts a foreign caller and lets it through for
  built-in kinds [7].

## 9. Process, docs and learning [8]

A lead (a Claude session) fans builders into git worktrees ("lanes"), lands
trains onto main through `scripts/land` (cherry-pick, build, vet, gates,
whole suites on the build VM, push), and CI deploys to staging. Several lanes
go through `scripts/land-queue`, which starts the next lane's suites while the
last one's CI and deploy run and holds its push until they pass. Memory is
CLAUDE.md (301 lines), 1,692 files under docs/ (43 MB), and a calibration
ledger of the lead's own claims (C20 to C198) [8].

Since 2026-12-22 the test suites carry 17 production invariants (`TestTE1_*`,
`bd0c32193`, K22), and the campaign has K23 (delivery and Paper substrate,
`docs/definitions/choir-delivery-and-paper-substrate-2026-12-22.md`).

Key paths: `scripts/land`, `scripts/land-queue`, `scripts/gates`, `docs/calibration/claude-ledger.md`,
`docs/current-architecture.md`, `docs/big-picture.md` (the plan), `docs/changes.md`,
`docs/definitions/choir-campaign.md` (the live missions).

Not true, though a reader would assume it:
- Until 2026-12-01 no single list of live work existed: ACTIVE.md, the mission
  graph and the roadmap disagreed [8]. Since then the plan is
  `docs/big-picture.md` and the list is the campaign; the three old files are
  retired. The campaign's rows M1 to M9 carry statuses last recorded on
  2026-11-24 and not yet re-read.
- Problem records are not closed when fixed (6 of 30 sampled "open" ones
  were fixed or moot) [8].
- Review output is not stored (`.agentic-consensus/` is gitignored), and a
  trailer's "review N" resolves to nothing [8].
- `docs/current-architecture.md` was rewritten as a fresh snapshot checked
  2026-12-25 (hosts, Paper, Exact Web, textures, vectors, world machine,
  Autoradio, voice, self-development, gaps); this map still holds older
  notes where the two differ [3][4][5][8].

## 10. Where the maps disagree with the docs or each other

- **Design documents: the newer supersedes the older where they conflict** (owner, 2026-11-24). Newest first for the learning engine and world machine: `docs/learning-engine.md` (governing doctrine, ratified 2026-12-16); `docs/design/world-machine-spec-2026-12-10.md` (governing architecture, abstract machine spec, and phased build plan, ratified 2026-12-16); `docs/design/owner-rulings-2026-12-09.md` (verbatim Dec 9–10 notes); `docs/design/world-machine-checkpoint-2026-12-10.md` (Point-A facts and empirical probes); `docs/evidence/four-stroke-tla-verification-2026-12-10.md` (TLC verification & `FourStroke.tla`); then the earlier pipeline drafts: `docs/design/desks-and-engine-2026-11-24.md`, `docs/design/ideal-form-draft-2026-11-23.md`, `docs/design/first-design-2026-11-22.md`, `docs/design/semantic-layer-2026-11-20.md`. Each older file says at its top what of it is superseded.

Each is open. Both readings are given.
1. Off-host backup. [1] saw a daily encrypted `offhost-backup` timer that
   ran at 02:34Z on 11-23, and read no restore-drill result. [2] says tape
   and snapshots have no off-host copy (owner: "we will offload the tape
   soon") and did not check whether the pg_dump/restic backup runs. Open:
   what the backup covers, and whether any restore of it has run.
2. Self-development status. [5] says the ledger shows a pass proof, revert
   proof and drills on 11-08 and 11-09, so the true line is "re-proven,
   untouched since"; current-architecture says "unknown whether it
   resumed"; [3] saw no engineering call in 24 h; ACTIVE.md says "paused
   2026-11-04" [5][8]. Open: whether it works today.
3. Cost per story. [3] gives 31.2 calls per publish and 22.5 per story
   woken; [4] gives 58 per distinct story published and 23 per story woken.
   Windows (21:00 to 00:00Z against 20:30 to 00:00Z) and denominators
   differ; not reconciled.
4. Which database is "Store B". [1] calls corpusd's `control` Store A and
   `graph` Store B; [2] and current-architecture say Store B is deleted
   (`vector_store.go` still says it is the authority). Open: the names in
   use today.
5. Checkpointing of the paper. Closed 2026-12-08: the guest compiles the
   cadence off and the host turns it on only for the drill computer and
   `class:test` (`nix/choir-home.nix`), so the paper's zero
   `computer_checkpoints` rows are the configuration. A checkpoint is not a
   rebuild input; a snapshot is.
6. Podcast worker. [4] says built, whether running unknown; [7] saw 0
   workers on Node B and says it runs only while a Mac session runs.
   Open: whether the Mac session runs now.
7. Which classes get `allow_busy` on a refresh. CLAUDE.md names
   `critical_protected` and `public_platform`; [1] found `allow_busy` for
   "an always-on platform computer" and `critical_protected` only in
   reclaim order. Open.
8. Docs-only commits and deploy. CLAUDE.md says they skip deploy; [1] cites
   a docs push that deployed (`22192b13b`) and [8] counts 15 of 25 CI
   failures on docs commits, at the deploy job. Open: the cause (the filter
   or the disk preflight).
9. Snapshot ceiling. CLAUDE.md and the recovery-plan comment give 540,000
    events and "about 40 minutes at 298 events/s inside a 90-minute
    deadline"; [2] found 113 events/s as the producer's worst case, a
    30-minute boot context, and no 90-minute deadline. Open.
10. The Seat 1 reviewer. CLAUDE.md carries two statements (Gemini through
    `agy`, or Sonnet); the rationale still says Devin first [8]. Open which
    is current.
11. Phone install. [6] had the owner's phone on the 2026-11-20 build;
    later [CH] puts the train on it beside the first app since 11-23.
    ACTIVE.md still says `autoradio-integ20` [6][8].

## 11. Known weak points

One line each; source in brackets.
- No host-side deploy rollback; only guest releases roll back (2 in 380
  walks) [1]. One health-read timeout marks a good install "incomplete" [1].
- No restore has run on a store over about 1 GB, none ever on the paper
  [2][CH]. Capture takes 66 min there; a v1 restore has no fallback [2].
- Restore is transient: no forward event, appends refuse until repair [2].
- One store costs about three on the host; Node B fell to 44 GiB free on
  11-22 and refused deploys and wakes [2][1]. No off-host copy of tape or
  snapshots is confirmed (section 10) [2]. Since B1/B2/B3 (K11 D2b; live restored
  drill proved on staging 2026-12-17; `go-choir-s3-backup-freshness` timer wired
  2026-12-17) both servers carry `choir-s3-backup` (daily encrypted S3 restic
  backup of local VM `data.img` clones excluding service VMs, SQLite `.backup`
  copies + deletion ledger, and host state trees without `pg_dump`), weekly
  `choir-s3-backup verify`, `choir-s3-backup freshness` (6h timer; fails when the
  last good backup is over 36 h old or the last run failed), and
  `choir-s3-restore-drill`.
- Most deploys expedite (77% of walks), so soak floors rarely apply [1][8].
- The dispatcher's 12 slots saturate (12/12, 33 agents due; waits to
  15m39s) [3][CH]. One host runs everything, no failover [1].
- Model calls: 9.3 per capture, about 23 per story woken; dollars per call
  unmeasured, 98% of calls on an unpriced model [3][4].
- Most captures are research's own reads (65% in one week) [4]; 21 of 55
  research runs had no objective; web searches did not fall [4][CH].
- Publishing is held mostly by the 2-outlet rule (about 84 of 173 holds)
  [4]. Three mechanisms ask which story a capture belongs to [4][D4].
- The paper runs on one unofficial vendor session; its free window ended
  2026-12-04, it has been refused since 2026-12-08 05:26Z, and the paid
  fallback's cost is read only in the gateway's daily line [3]. Entities: 29% not entities, 24% duplicates [4].
- Switches and limits against the repo's rules: Jev limiter (15/s, burst
  30, 32 in flight), 12 slots, 120 wakes an hour, 11 of 20 computer
  settings default off, `CHOIR_SNAPSHOT_DISABLE`, nix allowlists
  [3][4][1][2].
- Self-development unexercised for 13 days across 1,138 commits; default
  mode is apply with no human seat [5].
- Android's account boundary is built in lane `android-auth` but not deployed
  or device-proved; the owner's biometric action remains. The train fails its
  own proof; no run page exists on the web; public routes have no rate limit
  [6][7][CH].
- Hands-free voice and on-device models are unproved on a device [6].
- No single list of live work; 518 lane branches, none listed; the
  mandated read is about 115k tokens [8][CH].
- Ledger 3 days stale, a quarter unsettled; review output is not stored;
  fixed problem records stay "open" (6 of 30 sampled) [8].

## 12. Where to read next

- Changing the store or snapshots: `docs/definitions/choir-storage-
  efficiency-2026-11-22.md`; `internal/computerevent/appender.go`;
  `internal/snapshot/snapshot.go` with `internal/agentcore/
  snapshot_producer.go` [2].
- Changing a desk or the runtime: `internal/deskmanifest/manifest.go`;
  `internal/actor/dispatcher.go` with `internal/actorruntime/handler.go`;
  `internal/agentcore/tool_profiles.go` and `rlm_reduce.go` [3].
- Changing the Autopaper pipeline: `docs/design/desks-and-engine-2026-11-24.md` first, then `docs/design/first-design-2026-11-22.md`
  and the offline-slice evidence note; `internal/agentcore/
  source_schedule.go` (`HandleSourcePollDue`); `story_publish.go` [4][D4].
- Changing the phone app: CLAUDE.md "Product" bullet; `docs/reference/
  exact/deck.md`; `mobile/AutoradioLab/radio-runtime.ts`;
  `scripts/check-autoradio-native-boundary` [6].
- Changing a deploy or the host: `.github/scripts/node-b-ci-deploy` with
  `internal/vmctl/ring_walk.go`; `nix/choir-home.nix` and `nix/node-b.nix`; `docs/computer-
  ontology.md` [1].
- Changing self-development: `docs/design/selfdev-apply-and-revert-
  2026-11-06.md`; `internal/agentcore/freeze_candidate.go`;
  `self_development_standing_consensus.go` [5].
- The [campaign](definitions/choir-campaign.md) parks Kobo and compute
  credits as of December 22. Desk learning continues alongside Paper throughput.
- Catching up on what changed: `docs/changes/`, then the campaign's now
  card and `docs/big-picture.md` [8][CH].
- Checking a claim about "what exists": `docs/current-architecture.md`, but
  treat every "built, not deployed" cell as unchecked [8].
