---
definition_version: 7
readiness: executable
authority: 'the owner, 2026-11-27: "get our big picture into a campaign file, with the campaign tracking missions, many of which are required to reach app release milestones. the first mission is the docs transform"; "from this point forward, i dont see the campaign ever stopping. i may switch orchestrator or interface agents but the campaign will continue. theres always something one can do safely. you just have to calibrate your risk tolerance to the specific conditions you operate under".'
review:
  reviewer: none (the owner's statement is the authority; each station file carries its own)
  frozen_ref: none
  verdict: none
  evidence_ref: none
metamission:
  stations:
  # Earlier stations (K1, M4, K3, K4, K5, K6, K7, K8) were streamlined out of the active list on 2026-12-16 and bridged into docs/changes/2026-12-16-campaign-streamlined-to-world-machine-and-docs-cleanup.md (following the 2026-12-01 precedent). K10, K11 and K12 (complete) and the 2026-12-19/20 landings were graduated on 2026-12-20 into docs/changes/2026-12-20-campaign-advancement-and-rename.md; their goal files stay. Parked phone/host items remain in the table below. Station notes below say what is LIVE and what is only landed in code; the abstraction levels are defined in the body.
  - id: K9
    path: docs/definitions/choir-world-machine-learning-engine-2026-12-16.md
    readiness: executable
    status: working
    depends_on: []
    note: 'PRIMARY ACTIVE MISSION (owner, 2026-12-16): the unified four-stroke world-machine learning engine (WM0-WM8) across one shared hypergraph primitive, bundled REPL strokes, Choir lane-CI + Methods live feedback, capture local-region compression, hierarchical Autopaper newsroom with multi-horizon prominence and Choir self-citation, and personal privacy / anonymous aggregate seam. Supersedes K7/K8 and the 4 parked Dec 9 SPINE.v3 lanes. As of 2026-12-22 (`b427430de`): WM0/WM1/WM4 proved; 7-day lane-CI clock armed on d@e (to 2026-12-24T04:02:10Z); K9/K15 beats/entities/prominence (`7cc8e2d1f`), SQLite `readDB` + O(1) `rlm_inbox_cursor` (`da886f7dd`), Paper OOM rescue (`b98274107`), zero-rescan emergent beat promotion + `readConns=12` (`015cc0a6c`), and indexed trajectory run lookups + write-gen story-index cache (`b427430de`) all landed. In flight: One-System platform consolidation (Slice 1b `SnapshotCache` detached/write-through + Slice 2 `event_layer.go` strict Law L9/neighbor recall/shadow router + Slice 3 single `capture_router.go` + 1-source host search + Slice 4 legacy router deletion + Slice 5 `webxtract` pure-Go `html2+`). Next: prove Slice 1a live past min-10, train 1b+2, then score 7-day lane-CI on Dec 24.'
  - id: K13
    path: docs/definitions/choir-exact3-simplex-local-autoradio-2026-12-19.md
    readiness: executable
    status: working
    depends_on: []
    note: 'ACTIVE PARALLEL TRACK 1 (owner, 2026-12-19): Exact 3 iOS+Web cutover (Android parked until marketing readiness), continuous persistent GPU Simplex (`simplex.bin` cross-launch state), streamlined onboarding & on-device model configuration, and signed-out / no-Choir-computer local voice turns and retrieval. Consumes Seam 2 image attachments and emits Seam 1 listener feedback and Seam 3 take drafts. Landed so far: Build 21 `1.1 (508739)` is the phone baseline; the Exact 3 cutover and the onboarding/model-configuration streamlining are not done (onboarding now sequenced right after the thin client works, see Level 3).'
  - id: K14
    path: docs/definitions/choir-autoradio-desk-learning-2026-12-19.md
    readiness: executable
    status: working
    depends_on: []
    note: 'ACTIVE PARALLEL TRACK 2 (owner, 2026-12-19): promote `autoradio` from a 2-route manifest to a four-stroke desk in the Choir computer; learn content-driven clip length and listen-vs-skip taste through K9; carry signed-out listener state into a Choir computer as readable editable text. Uses Seam 1 Listener Feedback Event and Seam 3 Take & Distribution Draft API. Level 1: the Autoradio four-stroke desk answers user messages from the Chatbox and from the Kobo/thin-client speech path.'
  - id: K15
    path: docs/definitions/choir-sparse-beats-sandbox-reporting-2026-12-19.md
    readiness: executable
    status: working
    depends_on: []
    note: 'ACTIVE PARALLEL TRACK 3 (owner, 2026-12-19): Autopaper K9 revisit with a sparse adaptive beat graph on K9''s hypergraph (no dense empty taxonomy; coarsest live ancestor entry; crystallization on organic density + K9 forecast value + host capacity budget or explicit seed `ai -> ai/multi-agent-systems -> ai/multi-agent-systems/choir`; dormant fold-back preserving tagged stories), autonomous GitHub + disposable-sandbox Choir/OSS code reporting, and upgraded email & external data-source ingestion. Consumes Seam 2 image attachments.'
  - id: K16
    path: docs/definitions/choir-imagery-automated-media-team-2026-12-19.md
    readiness: executable
    status: working
    depends_on: []
    note: 'ACTIVE PARALLEL TRACK 4 (owner, 2026-12-19): rights-clean Image Corpus + on-demand generation serving Texture, Autoradio, Build 12 Dynamic Island, and Social, and a unified Takes + Comms multi-platform distribution desk (X, Bluesky, LinkedIn, audiograms, newsletters) behind supervised approval with engagement metrics feeding back into K9. Powers marketing launch and is offered as a flagship paid product ("let Choir automate your own media team!"). Provides Seam 2 and Seam 3 contracts. LIVE REALITY (2026-12-22, measured on live choir.news & Node B Postgres): 0/60 live front stories currently show visible images. Earlier AI-illustrated backfill (60/60) was intentionally disabled in `16266fe7d` (owner ruling 2026-12-21: no automatic AI illustrations on Autopaper stories; all 95 existing `ai_generated=true` rows are filtered from story reads, and `StartImageCorpus` no longer runs background AI backfill). Real-photo replacements — M2 Wikidata/Commons `EntityVisual` + `WikiQuery` + `BlockFigure` (`9b96ec274`) and web/Autoradio rendering (`3ed077fd7`) — are landed in code, but 0 non-AI attachments are live yet. Next: wire non-AI-only real photo attachment / Research `EntityVisual` + `BlockFigure` publishing so real photographs are visible on choir.news and Autoradio 1. Distribution drafts remain gated behind owner approval act and `DISTRIBUTION_*` credentials (January dogfood track).'
  - id: K18
    path: docs/definitions/choir-autoradio-gzhel-chat-scripta-2026-12-20.md
    readiness: executable
    status: working
    depends_on: []
    note: 'ACTIVE PARALLEL OVERNIGHT TRACK (owner principles, 2026-12-20; updated 2026-12-22: Scripta is tabled — getting chat working well inside Autoradio 1 and choir.news Exact apps covers it): Autoradio UX primitives and unified chat. Autoradio 1 v1.1 LANDED on the App Store (2026-12-21); immediate 1.1 QA fixes (hide PiP on visual-less segments + one-tap YouTube autoplay/PiP UX, `b1caa7786` + `f11221a59`) are landed on `origin/main`. Also LANDED: G1 (`12891f7c2`), G2a (`2269af8a8`), scrollable headings + full-screen reading (`f22702d62`), `ClipLocator` DAI shift (`f047f9460`), Slice A story image rendering (`3ed077fd7`), 1.1 polish + visual stage (`db46fdf43`), M3 unfolding transclusion & 3-mode chat (`3cf677235`), G2b server reprompt (`c3b1db8f7`, RED), Takes Apple 1.2 Report/Block (`7af87cc90`, `bb579581b`), 1.3 Magazine (`9967fc13f` + `3d252900b` + `e06f19758`, live HTTP 200 1.60s), Wave 6A G3 server multi-agent chat routes `/api/chat/*` + `SubmitPromptBar` (`be2379aae`, RED, deployed), and Wave 6B `choir.news` Exact Web WIMP W0 (`7c522c545`, deployed) with zero non-voice native growth (30 files / 2,760 lines / 12 names). Next: owner morning QA + TestFlight 1.2 archive (integrating K21 O1-O4 Free Tier & Onboarding), G3 mobile/web chat client loop, and 1.3 hybrid-encrypted Matrix chat (G4).'
  - id: K19
    path: docs/definitions/choir-textures-exact-yaegi-rlm-2026-12-20.md
    readiness: executable
    status: working
    depends_on: []
    note: 'ACTIVE PARALLEL OVERNIGHT TRACK (owner principles, 2026-12-20): Textures ARE Exact and the Go RLM / Yaegi doubled down. T0 (`71da8a1c2`), T1 (`96996d703`), T2 (`50c9da6a1`), T3 (`051ba0b5b`, RED), T4 (`ddb5f04ed`), M2 Wikidata/Commons entity visuals + Research REPL `24.0.0` + `BlockFigure` (`9b96ec274`), T5 recursive `beat.spawn` RLM & live `choir.texture_doc.v2` beat index (`79da54363` + `4904d0323`, RED, `deskprotocol` `25.0.0`), SQLite `readDB` + O(1) `rlm_inbox_cursor` (`da886f7dd`), Paper OOM/intake rescue (`b98274107`, RED), WAL read-pool actor log (`868fc6020`), P0 live paper health gate (`d5516f593`), zero-rescan emergent beats + `readConns=12` (`015cc0a6c`), and indexed trajectory run lookups + write-gen story-index cache (`b427430de`, deploying) are ALL LANDED. Note: premature Capture Desk flip (`cb4a68cc4`) was safely rolled back to live intake in `b98274107` while we consolidate onto ONE optimal router (`event_layer.go` + `capture_router.go` + `webxtract html2+`). Next: finish Slices 1b–5, wire deterministic `ProduceBeatIndexAt` + v2 story Textures, and Yaegi-Exact `TextureCheck`.'
  - id: K20
    path: docs/definitions/choir-autocapital-compute-source-credits-2026-12-20.md
    readiness: executable
    status: working
    depends_on: []
    note: 'ACTIVE PARALLEL OVERNIGHT TRACK (owner principles, 2026-12-20): Autocapital. C1 (shadow metering `autocapital_shadow_meter` in `control` DB, podcastworker journal hook, pure `internal/worldmachine/attribution.go`, `cmd/autocapital-shadow-report`, `scripts/measure-autocapital-ref`) LANDED at `18bfa7b36` (Seat 1 DeepSeek CLEAR, lane CI `50615242321` 30/30 green, Main CI `50617911219` 29/29 green) and PROVED LIVE on Node B: `87/87` exact-match rows against `go-choir-gateway` `inference succeeded` (`2,978,337` in / `116,849` out / `320,512` cached tokens, zero errors, zero balances/payouts). Next: run `autocapital-shadow-report` on a full trailing epoch for owner top-20 review and cross-host `measure-autocapital-ref`; C2/C3 stay pending behind C1 numbers + counsel. Level 4.'
  - id: K21
    path: docs/definitions/choir-free-tier-and-onboarding-2026-12-21.md
    readiness: executable
    status: working
    depends_on: []
    note: 'DEDICATED MISSION (owner, 2026-12-21; pulled into Autoradio 1 v1.2 on 2026-12-22): Free Tier & Onboarding. ALL FOUR stations (O1-O4) LANDED on `origin/main` (17860f959): O1 free-tier no-cloud-VM host admission split (`c0d4f149a`, RED, deployed & live 401 verified), O2 device-aware on-device model selection & storage-safe setup (`889b502c5`, deployed), O3 signed-out local voice turns & public-paper retrieval (`17860f959`, RED, 162 SwiftPM tests + real iPhone app compile ok, native boundary unchanged at 30/2,760/12), and O4 programmatic Exact Texture onboarding survey & signed-out/free-tier state carry (`f9cc43e6c`, deployed). Ready to ship integrated in Autoradio 1 v1.2 after staging zero-VM sign-up drill + slim-simulator cold onboarding QA tour.'
  - id: K17
    path: docs/definitions/choir-kobo-thin-client-and-autoradio-2026-12-20.md
    readiness: executable
    status: working
    depends_on: []
    note: 'ACTIVE OVERNIGHT MISSION (owner, 2026-12-20): make the Kobo N365 as useful as possible with Choir, Autopaper-first as a physical newspaper. S0 (fresh-first ranking `67ce8fae5`), S2 (thin-client `/api/autoradio/thin/*` + `internal/speechcache` `7ee91f68d`), and HTML story attrs (`cf7c9835d`) are LIVE on staging. Kobo N365 (`yusefmosiah/oboe` `2485bd374`, deployed & running on N365 with custom `kobod` and auto-update disabled): Newspaper Mode V1 with inline links, 5-slot persistent bottom bar (`Prev|Stories|Related|Radio|Next`), horizontal swipe paging & back gesture, and `/thin/programme` Autoradio view. Still open on S3: on-device server speech playback, `/thin/queue` paging + ETag/304, and V0 clip relocation. Level 1/2.'
  - id: K22
    path: docs/definitions/choir-test-efficacy-and-speed-2026-12-22.md
    readiness: executable
    status: working
    depends_on: []
    note: 'DEDICATED MISSION (owner, 2026-12-22): 10-100x test efficacy and speed redesign (`TE0`-`TE3`, `docs/design/test-efficacy-and-speed-redesign-2026-12-22.md`). Baseline at `3430aa4a7`: 759,316 test LOC (668,612 Go test LOC vs 686,359 Go prod LOC; only 0.81% `t.Parallel()`; 535 `time.Sleep` waits; 18m26s Go CI wall clock / 143m28s runner time) while 6 live production escapes slipped past isolated unit tests. Three slices: TE1 six executable production invariants + historical escape counterexample harness (+1.5-3k LOC), TE2 template-DB cloning + virtual clocks + global-state removal + `t.Parallel()` (-10-25k LOC, >=30% faster CI), TE3 kill-preserving consolidation & brittle source-text deletion (-60-120k LOC). Queued behind active P0 Paper SQLite `/health` recovery.'
start:
  captured_at: 2026-12-22T05:15Z
  source:
    canonical_ref: origin/main b427430de
    deploy_identity: 'staging (Node B + Node A) serving 230bc37c4 (Main CI 50970913800 green; P0 paper-liveness-probe live on Node B); Slice 1a b427430de (indexed trajectory run lookups + write-gen story-index cache) landed on origin/main and deploying via Main CI 50978750578'
  what_is_true_now:
  - Autoradio 1 v1.1 LANDED on the App Store (2026-12-21); 1.1 QA fixes for PiP visual-guard and one-tap YouTube autoplay/PiP (`b1caa7786` + `f11221a59`) plus 1.2/1.3/1.4 Exact features are landed on `origin/main` with the native ceiling unchanged at 30 files / 2,760 lines / 12 names.
  - 'P0 Live Paper Health Gate is live (`d5516f593`, 2026-12-21): `scripts/paper-liveness-probe.py` (anchored Firecracker boot banner, OOM/publish_stale/health_unhealthy/disk_critical/inference_quiet) runs in `node-b-host-alerts` and `scripts/check-live-paper-health` gates every deploy and feature wave.'
  - 'One-System Consolidation Sprint active (2026-12-22, guided by Opus 5.6 + GPT-6.3 Astra reviews and live Paper VM traces): retire the 3 overlapping half-built capture routers (`intake_labels`, `arrival_task`/`management_task`, single-entity attach) and consolidate onto ONE pipeline: `webxtract` pure-Go `html2+` -> Store B (`capture_ready.go`) -> `event_layer.go` (strict Law L9 + unmapped neighbor recall + 1-source host corroboration search) -> `capture_router.go` -> Texture/Beat RLMs.'
  - 'Claude 5.6 defaults landed (`bf24bfc61`, deployed); Mac disk reclaimed from 122 GiB to 291 GiB free (only iOS 27.3 simulators kept); free-tier models remain primary with paid providers as backup only.'
  - 'Live missions on 2026-12-22: K9 (world-machine learning engine & platform consolidation), K13-K16 (Dec 19 tracks), K17 (Kobo N365), K18-K20 (Dec 20 tracks), and K21 (Free Tier & Onboarding, O1-O4 landed), coordinated under docs/big-picture.md.'
  worktrees:
  - path: .lane/trees/docs-campaign-and-html-surfaces
    status: clean
    class: goal_candidate
    owner: the lead of this session
    touch: goal_owned
    recovery: lane rm docs-campaign-and-html-surfaces after it lands
  - path: every other lane under .lane/trees
    status: unknown
    class: other_agent_wip
    owner: other agents and the lead of other sessions
    touch: forbidden
    recovery: leave in place
finish:
  deliver: The campaign does not finish. It is the standing list of missions, and it is in good order when every mission in it is working, observing, complete or superseded with named evidence, and the next mission's goal file is written before the current one closes.
  artifact: this file's station list and each station's own goal file
  acceptance:
  - action: read each station file's now.status
    proves: no mission is listed here that nobody is working, and none is called complete without its own evidence
    evidence_class: goal file state
  - action: read docs/big-picture.md beside this file's station list
    proves: every version's needs in the plan are either a station here or named in the table below as not yet a mission
    evidence_class: human inspection
  rollback: revert the commit of 2026-12-01 that folded the standing metamission in; that file is kept, marked superseded, and becomes runnable again
  landing:
    required: false
    environment: not_applicable
    required_receipts: []
value:
  better_means: the share of the campaign's work that runs without the owner's prompting goes up, and the owner's time goes to questions only the owner can answer, approvals of irreversible acts, and sessions of design
  goodharting_would_be: a long station list nobody is working; missions marked working to look busy; questions put to the owner that had a safe default; this file growing station detail; a version counted as shipped that the App Store has not accepted
homotopy:
  realism_axis: each mission is one station entry and its own file
boundaries:
  mutation_class: green for this file; each mission states its own
  authority_sources:
  - the owner's words distilled into docs/operating-contract-rationale.md (from retired docs/inbox.md)
  - AGENTS.md
  - each station file's authority
  must_preserve:
  - every must_preserve of each station file
  - one Mac native build at a time through the lock
  - 'anything irreversible waits for the owner: a destructive act in production, deleting a person''s data, restricting who may push to main, spending money'
  excluded:
  - 'station detail: a station''s now card is its own authority'
  - a calendar. The versions are an order of emphasis (owner, 2026-11-27).
  protected_surfaces: []
decisions_for_the_owner:
- id: D2
  question: Is the version table's reading of what each version needs correct, in particular that a price and a way to pay, the platform's secrets vault and backups in a third place are needed before 1.2?
  why: It decides which platform missions are authored next and how early.
  options: as drafted; move the vault and backups later; other
  default: as drafted, since being early on these costs less than being late
owner_rulings:
- on: 2026-12-22
  decision: Make the 3-slice 10-100x test efficacy and speed redesign its own campaign mission (K22)
  said: '"ahhh, we should look into all of our tests. they take so much time. are they protecting us from bad code? not well enough. we can 10-100x our test efficacy, impact per line of code" and "tests 3 slice redesign need be its own mission; keep docs updated"'
  read_as: 'Add K22 (`docs/definitions/choir-test-efficacy-and-speed-2026-12-22.md`, `TE0`-`TE3`) backed by GPT-6.3 Astra Low''s baseline audit (`docs/design/test-efficacy-and-speed-redesign-2026-12-22.md`): build six executable cross-component production invariants + historical escape counterexample harness first (`TE1`), then accelerate fixtures via template-DB cloning / fake clocks / `t.Parallel()` (`TE2`), then consolidate/delete 70-140k redundant or brittle test lines strictly under the kill-preservation rule (`TE3`).'
- on: 2026-12-22
  decision: Programmatic Store B image collections in Sources (fallback hero, Research/Texture editorial authority), cinema-verite multi-image sequences, RLM process-trace disclosure, and Choir Desk Exact web+mobile v0 spike
  said: '"story images can be cheaply associated through the object graph. we should leave story images to research and texture desks. but at the same time, the initial selection of images to include can be set programmatically, from the hybrid vector database and object graph -- so, that collection should be visible in sources, and make for a fallback hero image if no image exists."; "(one thing to think about is that we should have some way, in a texture, without too much effort, but also without distracting users with too much information, be able to open up the chat logs of the rlm agents, and see their repl functions, prompts, contexts, and multiagent communications. sources is a glimpse at this.)"; "a texture with multiple images implies presenting the images in sequence. really we can do so arbitrarily programmatically. this is computational cinematography, live streamed, and cinema verite (centering real world source content in the video)"; "we should make a choir desk web app with exact. we can get all of our docs and live data visualized in it. just making it work now as a spike will help us design the api for fitting it as a rlm inside choir. and making the ui will be v0 of the ui inside choir.news and autoradio 1 apps"'
  read_as: '(1) Story images stay real, non-AI, and under Research/Texture editorial authority, while Store B programmatically associates a candidate image collection via the object graph + hybrid vector DB (surfaced in Sources and serving as fallback hero when unpicked). (2) A Texture with multiple real images sequences them programmatically as cinema verite computational cinematography (Autoradio visual stage + 24/7 broadcast stream). (3) Add a quiet progressive-disclosure RLM trace inspector beside Sources (REPL cells, prompts, contexts, multi-agent records; disclosure-filtered on public Autopaper). (4) Build Choir Desk v0 in Pure Shared Exact (`mobile/AutoradioLab/`) visualizing docs + live Choir data over a typed RLM-ready `choir.desk.snapshot.v0` contract, serving directly as v0 UI for `choir.news` Exact web and Autoradio 1.'
- on: 2026-12-22
  decision: Integrate Free Tier & Onboarding (K21) into Autoradio 1 v1.2; table Scripta; honest K16 live image accounting (0/60 visible)
  said: '"so, free tier and, onboarding maybe should be iintegrated in app v1.2.. scripta is tabled. getting chat working well inside autoradio 1 and choir.news exact apps covers that. it says images live, but they arent live (visible) on choir.news or autoradio 1 app"'
  read_as: '(1) Pull K21 Free Tier & Onboarding (O1-O4, already landed on origin/main) into Autoradio 1 v1.2 alongside Paper/Radio/Living Textures and 1.1 PiP/YouTube fixes. (2) Table Scripta — unified chat inside Autoradio 1 and choir.news Exact apps covers the chat surface completely. (3) Correct K16 status honestly: 0/60 live front stories currently have visible images because `16266fe7d` disabled automatic AI story images and filters all 95 existing `ai_generated=true` rows out of reads, while 0 non-AI real photos are attached yet; real-photo sourcing (non-AI Wikidata/Wikimedia attachment and/or Research `EntityVisual` + `BlockFigure`) must be wired and verified live on `choir.news` and Autoradio 1 before calling images live.'
- on: 2026-12-22
  decision: One Optimal System platform consolidation, 1-source host corroboration search, pre-Jev webxtract extraction, free-tier token discipline, model routing, and interactive HTML architecture/campaign surfaces
  said: '"The overlapping half built systems need to GO! One optimal system replaces it. Let''s make architectural diagrams of the whole system, that''s a good way to do it. Indeed, we should make html pages for this. Not just markdown. This is the kind of content which should eventually be made by the choir desk as exact textures." Also: "I don''t want to expand spend rn. Let''s stay with paid as backup for now. Expanding our token budget should be separate from the architectural upgrades. But yes let''s go with capture desk and story/beat routing"; "Yea do quick offline benchmark [of taehnkim/webxtract], and Yes we should do web search for events with 1 source"; "We should really focus on clean smart architecture. We can use opus low and gpt 6.3 Astra low for more architectural design thinking as needed. And you, neon high, are also good for design. Sonnet and DeepSeek better for review and implementation."'
  read_as: 'Dedicate the 2026-12-22 overnight sprint to platform architecture consolidation (Slices 1a-5) before returning to app QA: (1) eliminate Paper VM SQLite scan storms (1a indexed trajectory runs + write-gen story-index cache; 1b detached write-through SnapshotCache), (2) upgrade `event_layer.go` as the single event router (strict Law L9 PublisherKey, unmapped neighbor recall in the same Jev call, shadow routing, batched `wm_bundle` commits), (3) cut capture routing over to `capture_router.go` backed by Store B `capture_ready.go` plus 1 crash-safe loop-proof host web search per promising single-outlet event (zero LLM session) and widen Texture lane, (4) delete competing legacy routers (`intake_labels`, `intake_job`, `arrival_task`, intake `management_tasks`) while preserving replay decoders, (5) port MIT `taehnkim/webxtract` (`tiny.bin`) to pure no-cgo Go (`html2+`, benchmarked at 9.36 ms median and 48% boilerplate stripped on 55 live Choir captures) feeding Store B vectors/BM25/`entitytext`/`event_layer`, plus deterministic `ProduceBeatIndex` and v2 story Textures. Free-tier models stay primary with paid providers as backup only. Architecture/campaign HTML surfaces live in `docs/design/` as prototypes for future Choir-desk Exact Textures.'
- on: 2026-12-21
  decision: P0 Live Paper Health Gate, Claude 5.6 defaults, tech-reporter skill variant, and Mac cleanup (iOS 27.3 only, drop legacy mike)
  said: '"We should learn from this. We need better health checks. And if such a broken deploy were to happen again, we should notice asap, investigate and fix automatically as P0 interrupting continued feature development." Also: "Claude 5.6 came out, so sonnet and opus should use 5.6 now"; "Drop Mike. We renamed it to scripta so that stuff is old. Be aggressive with deletion within reason"; "keep the latest 27.3 [simulators] only"; "i want another variant of reporter, tech-reporter ... which focuses on software architecture and the why and how of design and implementation."'
  read_as: 'Codified in AGENTS.md and landed in `d5516f593` (P0 live paper health probe + host alerts + `scripts/check-live-paper-health` deploy-interrupt rule) and `bf24bfc61` (Claude Sonnet/Opus 5.6 defaults across AGENTS.md, Nix gateway relay, `anthropic_relay`, `claudedelegate`). Mac reclaimed +169 GiB (122 -> 291 GiB free) with only iOS 27.3 slim simulators kept.'
- on: 2026-12-21
  decision: 10-day finish-strong 4-version cadence (1.2-1.5), dedicated Free Tier & Onboarding mission (K21), and App Store Exact visual-stage boundary
  said: '"10 days of 2026 remain. Goal: Finish Strong. ... I want 2 versions per week. With 1.3, we launch ready. 1.2 is paper & radio. 1.3 is takes & publishing. Onboarding needed too. 1.4, onboarding. 1.5: visual radio. ... Ahh, we should make our free tier its own mission. Well, combine it with onboarding since both heavily involve selecting the right on-device models. And let''s review the App Store rules again. I think we can ship visual radio in app even with visuals made by exact. What we won''t do is ship novel appagents without app review."'
  read_as: 'Sequence Dec 21-31 into 4 App Store releases (1.1 Build 510786 submitted Dec 21 -> 1.2 Paper, Radio & Living Textures -> 1.3 Takes, Magazine & Encrypted Chat [Launch Ready] -> 1.4 Free Tier & Onboarding [dedicated mission K21] -> 1.5 Visual Radio & Choir-in-Choir) while Capture Desk, K9/K15 wiring, Entity Visuals, K19 T5, Matrix VMs, and choir.news Exact WIMP deploy continuously. Under Apple 2.5.2/4.7, DPLA 3.3.1(B), and Google Play Device & Network Abuse: editorial Exact Textures and desk-authored Visual Radio Exact visuals (native declarative blocks + zero-bridge sandboxed WebView visual stage) ship OTA in Autoradio, while novel AppAgents never ship OTA without App Review (they run on choir.news Web first).'
- on: 2026-12-21
  decision: computational cinematography lives inside Autoradio (no separate "Autovision" product surface); generative media are constitutive elements of a code-authored stream
  said: '"autovision, i dont think we want to name a new product surface. basically, autovision is anything and everything. my vision has always been computational cinematography... we do news, then radio. and radio (eg the autoradio 1 app) includes autovision, of course. currently we are adding images to our news stories. the simplest form of autovision is turning those images from the stories backing the autoradio segments into a slide show that plays paced by the segments. just as the autoradio desk produces the personalized sequence of segments, it, or perhaps a separate but connected autovision desk would produce the visual stream. with an intelligent producer, an agent with a repl in a complex stateful multiagent system, incredible video streams can be produced. and generative video and images can be used to great effect of course. it''s just that they work better as constitutive elements of the produced stream rather the stream itself."'
  read_as: 'Keep product surfaces disciplined (Autopaper -> Autoradio; no standalone "Autovision" surface). Computational cinematography ships incrementally inside Autoradio: (1) segment-paced backing-story image slideshows on the Autoradio stage now, (2) a connected visual/broadcast producer RLM with a REPL composing continuous Exact Texture streams where generative images/video are constitutive elements rather than the stream itself.'
- on: 2026-12-21
  decision: Dec–Feb coordinated horizon — platform/apps awesome in Dec, dogfood autonomous comms/marketing in Jan, turn-key org comms package + multiway social + hybrid-encrypted chat + "Texture all the things" by Feb
  said: '"my plan is for the rest of december to get the platform and apps awesome, then focus january on comms and marketing, building autonomous systems (the live stream is a1 content marketing)... january, i get my comms and marketing together. february, we provide that package for others. so, by february, it is turn-key for an org to automate their comms with choir. they can ingest what they need, get text and audio and visual briefs continuously, communicate back into the system... the tools and patterns we develop and discover for media synthesis (understanding) and synthesis (creation) are valuable to others. and the value scales with usage... by february we will not just have choir as an automatic newspaper and radio, not only will autoradio be fully multiway/social, we will also have private hybrid encrypted human user chat, and we will have, now our key new-ish idea, texture all the things. exact texture... compare with artifacts, which are created by chat threads. a texture is the abstraction of the chat thread. then, the prompt bar is the input, and the agent response is arbitrary ui change... all rlms should have texture tools; let texture be the versioned state for all persistent agents."'
  read_as: 'Coordinated across docs/big-picture.md and docs/design/universal-texture-agent-context-and-exact-bridge-2026-12-21.md: (1) Rest of Dec: real rights-permitted images + visible article rendering (Slice A), Autoradio 1.1, native Exact chart pattern Textures, Yaegi-Exact TextureCheck bridge, and Texture-as-agent-context substrate; (2) Jan (dogfood on owner/Choir first): 24/7 interactive Exact+FFmpeg broadcast streaming (dedicated encoder hardware arriving in 1–2 weeks; research in docs/design/autoradio-broadcast-stream-research-2026-12-21.md) as A1 content marketing, plus Apify/social beats (X "Characters" AI Discourse Beat, TikTok reading/clipping/streaming); (3) Feb: package the January stack turn-key for organizations (custom ingest -> continuous text/audio/visual briefs -> two-way prompt/Texture control -> automated outbound comms, compounding shared understanding & creation patterns with usage), alongside multiway social Autoradio, private hybrid-encrypted human user chat, and Exact Texture as the abstraction of the chat thread. Visual Texture library (rothko_field) stays gated behind mobile compute-bounds research; Markets data feeds stay foundations-first.'
- on: 2026-12-20
  decision: onboarding and model configuration come right after the thin client works
  said: 'Relayed by the orchestrating agent in the session of 2026-12-20, not a verbatim owner quote: model configuration and onboarding come right after the thin client works, not delayed indefinitely. Onboarding is the ultimate fallback, and the live integration test of the Autoradio four-stroke desk and the Chatbox (text and both voice modes). Onboarding is a Texture: an interactive Exact visual survey where a person selects interests and slides them left or right for tactile intensity, using the same Gzhel horizontal-swipe primitive as K18.'
  read_as: 'Refines the ruling below that deferred onboarding behind the core systems and pricing/credit logics: it is Level 3, sequenced straight after Level 1/2 (thin-client contracts, the Autoradio desk and the Chatbox) work, ahead of Autocapital. docs/big-picture.md is updated in the same change. The wording is the orchestrator''s; the owner is asked to confirm or correct it.'
- on: 2026-12-20
  decision: launch K17 Kobo physical-newspaper/Autoradio thin-client overnight mission
  said: '"connected. i do want to make this kobo as useful as can be given the choir platform. thats our overnight mission, which will be executed by the choir orchestrator''s subagents. the spike proved that we can easily get autopaper running. thats already worth something. its the physical newspaper. its me waking up and not using surveillance media first thing. of course we will scale hardware of the eink, but this is what we have today, and we cherish it. indeed, the more thinly we can run choir, the better. it seems we do need some on-device voice model to do podcast time matching." and "we dont need to, we really should consider not to, skipping ads. an ad or two isnt the worst thing here or there. rather get more content with some ads than less/worse content -- or excess resource utilization -- to skip ads"'
  read_as: 'K17 (docs/definitions/choir-kobo-thin-client-and-autoradio-2026-12-20.md) is an active working mission: P0 makes the real Autopaper surface (`kobo-choir`, real content over HTTPS) the Kobo physical newspaper; the presentation-only `a0`/KOReader shells are discarded (A0 superseded); ads are tolerated, never skipped; the client stays as thin as possible; only a narrowly scoped on-device voice model is allowed, and podcast clip time-matching so far needs none because it uses the deterministic spectral fingerprint (internal/podcastfp).'
- on: 2026-12-20
  decision: product sequence Autoputer -> Autopaper -> Autoradio -> Autocapital; Textures are Exact; K18-K20 overnight tracks
  said: 'Product sequence Autoputer -> Autopaper -> Autoradio -> Autocapital; onboarding waits until after the core systems and the pricing/credit logics; getting Autoradio solid is the proof positive; Autocapital is the next major unlock; Textures ARE Exact; desks, beats and sub-beats are all RLMs; the shared thin-client voice pipeline is a permanent architectural invariant (as recorded in docs/big-picture.md, "Architectural principles (owner, 2026-12-20)").'
  read_as: 'Three parallel overnight stations are added beside K9, K13-K16 and K17: K18 (Autoradio Gzhel surfaces, full-screen chat, Scripta unification), K19 (Textures are Exact, Yaegi RLM checks, management backlog) and K20 (Autocapital, shadow stage first). Onboarding is deferred behind the core systems and pricing/credit logics. Refined the same day by the ruling above: onboarding is sequenced right after the thin client works.'
- on: 2026-12-19
  decision: roadmap to marketing, Android on hold, and K13-K16 parallel tracks
  said: '"Android is on hold until marketing readiness"; refined product sequence to marketing: (1) Design touches — Exact 3 cutover + continuous persistent GPU Simplex (simplex.bin cross-launch state) -> (2) onboarding & on-device model configuration streamlining -> (3) signed-out / no-Choir-computer local voice turns & retrieval -> (4) Autoradio desk in Choir computer + K9 listener learning (clip length, listen vs. skip) -> (5) recording, publishing & distributing takes unified into the Automated Media Team / Metaplatform -> (6) Autopaper K9 revisit + sparse, dynamically grown hierarchical beats (`AI -> Multi-Agent Systems / Multiplayer AI -> Choir` seeded; autonomous GitHub + sandbox code reporting on Choir and OSS tech) -> (7) rights-clean Image Corpus + on-demand generation serving Texture, Autoradio, Dynamic Island, and Social -> (8) better email & external data sources -> (9) marketing launch powered by the Choir automated media team, also offered as a flagship paid product: "let Choir automate your own media team!"; listening to news alone does not inspire people to record takes — automating multi-platform content publishing (X, Bluesky, LinkedIn, audiograms, newsletters) makes Choir a metaplatform and key distribution channel.'
  read_as: 'Android is parked until marketing readiness; Exact 3 cutover proceeds immediately on iOS and Web with Build 12 (`1.1 (507362)`, origin/main `b9c5da329`) as the TestFlight baseline. Campaign adds four active parallel stations K13-K16 beside K9: K13 Exact 3/Simplex/onboarding/signed-out local voice, K14 Autoradio desk promotion + K9 listener learning + state carry, K15 sparse adaptive beats + Choir/OSS sandbox code reporting + data sources, K16 image corpus/generation + Automated Media Team metaplatform. Three decoupling seams: (1) Listener Feedback Event, (2) Story/Segment Image Attachment, (3) Take & Distribution Draft API. Recorded in docs/big-picture.md.'
- on: 2026-12-16
  decision: launch K12 Autoradio TestFlight Batch 1 mission under dedicated Neon orchestrator
  said: '"note, we still havent gotten the podcast fixes onto my phone; so theyre not on testflight or app store either. indeed, since app goes through review, i want to batch a bunch of changes. theres that, and other fixed needed. some, to speed up the loading of content, i recall trying and failing to do. others, which involve bugs that cause playback loops or crashes, are hard to describe and will require using-with-telemetry and/or reporting crash logs." and "spin up a dedicated Autoradio mission & Neon orchestrator"'
  read_as: 'Added K12 (docs/definitions/choir-autoradio-testflight-batch1-2026-12-16.md) as an active campaign mission alongside K9 under a dedicated Gemini 4 Neon orchestrator: A0 goal file/claim, A1 podcast clips end-to-end, A2 radio citation marks fix, A3 measured loading speedups & Exact turn-budget hotspots, A4 persisted Exact ring-buffer/loop telemetry + minimal native MetricKit/AVAudioSession reporter to user''s Choir computer, A5 TestFlight Build 1 verification and Release archive.'
- on: 2026-12-16
  decision: launch K11 tiered storage, disk reclamation, and S3 cold archive mission
  said: '"Hmm, we need to clean up node b disk. What can we get rid of? What''s redundant? What can be stored on node a only? And our slow local disk backup (choirarchive external drive on this Mac). And don''t we have an aws s3 backup now? Let''s think about the data architecture. We shouldn''t be using node b as cold storage." and "make all 3 steps a new mission (confirming deletion of mike-node-a from choirarchive) and start it with a new neon orchestrator"'
  read_as: 'Added K11 (docs/definitions/choir-tiered-storage-and-s3-cold-archive-2026-12-16.md) as an active campaign mission alongside K9 under a dedicated Gemini 4 Neon orchestrator: D1 immediate reclamation (including mike-node-a on ChoirArchive) + deploy/Matrix unblock, D2 backup fix + S3 restic B2/B3 restore drill + superseded-image reaper, D3 permanent S3 cold-tiering for sealed tape-seg, capture-bodies, append receipts, and file-cas chunks.'
- on: 2026-12-16
  decision: streamline campaign to K9 + K10 and bridge retired stations into changelog
  said: '"i think you should have a hydrogen subagent go through the docs and archive the old ones, and delete the old archive (we haven needed them in a while). that should be its own mission in the campaign. i think it can run concurrently to the learning engine" and "lets get both missions in the campaign ... maybe we should clear up the campaign, pass it into the changelog. thats part of upgrading and streamlining the docs. thats the bridge"'
  read_as: 'Campaign active list is streamlined to K9 (world-machine learning engine, primary) and K10 (docs archive cleanup via Gemini 4 Hydrogen, concurrent). Earlier stations K1, M4, K3, K4, K5, K6, K7, and K8 are passed into docs/changes/2026-12-16-campaign-streamlined-to-world-machine-and-docs-cleanup.md.'
- on: 2026-12-16
  decision: active mission K9 (world-machine learning engine) and focus
  said: '"this should be a throughline mission, and the active mission in the campaign" and "stick to the learning engine for now. its the real core, the part that needs to be derisked. the autoradio stuff is straightforward enough"'
  read_as: 'K9 (docs/definitions/choir-world-machine-learning-engine-2026-12-16.md) is the active mission in the campaign, superseding K8. Build the unified hypergraph four-stroke engine aggressively in ordered, verified phases (WM0 -> WM1-WM3 -> WM4-WM6 -> WM7-WM8) so live feedback guides course correction. Keep Autoradio fixes parked until the learning engine runs autonomously.'
- on: 2026-12-08
  decision: 'order: core before product'
  said: "i realize that we need all these infrastructural and core improvements before we return to product work. well, we got on the app store with the last architecture. now we need to build for scale"
  read_as: 'K6, K7 and K8 come before the return to app and product work (K3''s remaining phone work, the rows for the app made nice, takes, discovery). It replaces, for these three, the order of 2026-12-01 and 2026-12-06 in which the app followed the infrastructure work alone. Not read as stopping M4 or any landing already in flight. Recorded in docs/design/owner-direction-autopaper-scale-and-learning-2026-12-08.md, "Order: core before product".'
- on: 2026-12-08
  decision: the next stage (K6, K7, K8)
  said: "I think the point is that between those three servers, we should be able to be resilient to downtime and, durable with respect to user data."
  read_as: 'with, the same day: "perhaps scaling should be done with multiple vms and the right protocol for desk-to-desk comms across vms. this is how users agents would interact as well" and "every message must be a learning signal". The owner''s words are in docs/design/owner-direction-three-hosts-and-a-minimal-home-2026-12-08.md and docs/design/owner-direction-autopaper-scale-and-learning-2026-12-08.md. The lead authored three stations from them (K6, K7, K8) and marked K5 superseded. The owner did not say "add these to the campaign"; the station files are drafted and each carries its decisions with defaults.'
- on: 2026-12-01
  decision: one plan
  said: "Yes, we should make the big picture replace active.md, the mission graph, and campaign reflect the standing metamission. And we will revise the big picture ofc."
  read_as: 'docs/big-picture.md is the plan and replaces the roadmap of 2026-10-31, docs/archive/ACTIVE.md and the mission graph (this file''s former D1, and D3 of the docs transform); the nine missions of the standing metamission are stations of this file, which is the one /goal runs; the owner revises the big picture.'
- on: 2026-12-01
  decision: order
  said: "I think we can do the infrastructure work now while other stuff is blocking on decisions."
  read_as: K4 is worked now, beside what is left of K3, without waiting for K3 to close. Its own decisions N1 to N8 keep their defaults, and anything irreversible on a host still waits for the owner.
- on: 2026-11-27
  decision: order
  said: "docs transform precedes into sdlc improvements, as that is the next code thing, then exact cutover finishing and android launching."
- on: 2026-11-27
  decision: authority
  said: "we should be aggressive. looking to land as much as possible always."
  read_as: a mission lands what passes its checks and review without waiting for the owner; what is irreversible still waits, on the owner's earlier word in the same session ("approvals for irreversible decisions").
- on: 2026-11-27
  decision: role
  said: "my role becomes answering questions posed by the agents that cant be answered without me, approvals for irreversible decisions, and communicating with the system naturally as part of my expression and co-understanding with it."
now:
  status: working
  slice: 'One-System Platform Consolidation & P0 Paper Stability Sprint (`origin/main` at `b427430de`). Landed & deployed since 17860f959: Paper OOM/telemetry/intake rescue (`b98274107`, RED), WAL read-pool actor log (`868fc6020`), Claude 5.6 defaults (`bf24bfc61`), Autoradio 1.1 PiP/YouTube UX fixes (`b1caa7786` + `f11221a59`), Wave 6B `choir.news` Exact Web WIMP W0 (`7c522c545`), P0 Live Paper Health Gate + Node B host alerts (`d5516f593`, proved live), zero-rescan emergent beats + `readConns=12` (`015cc0a6c`), Wave 6A K18 G3 multi-agent chat routes `/api/chat/*` + `SubmitPromptBar` (`be2379aae`, RED), and Slice 1a indexed trajectory run lookups + write-gen story-index cache (`b427430de`, deploying now via Main CI `50978750578`). Autoradio 1 v1.1 LANDED on App Store; Mac reclaimed to 291 GiB free; Opus 5.6 + GPT-6.3 Astra architecture reviews and 55-capture `webxtract` offline benchmark complete. Slices 1b (Sonnet 5.6) and 2 (DeepSeek) building in parallel.'
  source_ref: origin/main a8a9dd8f1
  deploy_identity: 'staging (Node B + Node A) serving b427430de (Slice 1a proved 96x read-pool wait drop and fresh 5-source publish at 05:49Z); train-slice1b-slice2 a8a9dd8f1 (Lane CI 50983925134 100% green) landed on origin/main and deploying to staging now; Autoradio 1 v1.1 LIVE on App Store.'
  candidate:
    id: none
    state: none
    ref: none
    base: none
    digest: none
    scope: []
  conjecture:
    id: K-C1
    calibration_claim: 20261222T0608Z-train-slice1b-slice2-clears-snapshot-timeouts-and-raises-recall
    claim: see K9 (WM-1, claim 20261216T0746Z-world-machine-phase1-beats-base-rate-on-lane-ci), train-slice1b-slice2 live Paper proof (claim 20261222T0608Z), and the K13-K21 station conjectures; this campaign file makes no separate claim of its own
    test: scripts/check-live-paper-health and live console trace past minute 10 on a8a9dd8f1 plus the K9 and K13-K21 station proofs
    edge: independence
    delta_o: one verified phase at a time with real receipts before locking the next; a station is not called live until its live counts are non-zero and scripts/check-live-paper-health exits 0
    scope_if_supported: none of its own
    status: active
    evidence_refs: []
  decision:
    what: 'Campaign active list is K9 plus parallel tracks K13-K21 arranged in abstraction levels 0-4, governed by the P0 Live Paper Health Gate (`d5516f593`) and tonight''s One-System Platform Consolidation ruling (retire overlapping capture routers onto `webxtract html2+` -> Store B `capture_ready.go` -> `event_layer.go` + 1-source host search -> `capture_router.go` -> Texture/Beat RLMs; free-tier models primary with paid backup). Coordinated with the 10-day 1.2-1.5 App Store cadence and Dec-Feb horizon in docs/big-picture.md.'
    kind: architecture
    status: settled
    evidence_ref: docs/big-picture.md
    owner_ratification_ref: owner rulings 2026-12-19, 2026-12-20, 2026-12-21, and 2026-12-22 (One Optimal System, 1-source search, webxtract, P0 health gate, free-tier discipline)
  belief:
    believed_state: 'Autoradio 1 v1.1 is LIVE on the App Store; 1.1 PiP/YouTube fixes (`b1caa7786`+`f11221a59`), all planned 1.2/1.3/1.4 Exact client & server slices (including Wave 6A `/api/chat/*` and Wave 6B W0 Exact WIMP), Claude 5.6 defaults (`bf24bfc61`), and the P0 live paper health gate (`d5516f593`) are landed on `origin/main` (`b427430de`). Slice 1a (`b427430de`) targets the exact Paper VM `store_stalled` hotspot (`ListLifecycleRunsByChannel` + uncached `PublishStoryIndex`) profiled on `230bc37c4`; Slices 1b (SnapshotCache) and 2 (`event_layer` L9 + neighbor recall + shadow router + `wm_bundle` batch) are building in parallel.'
    main_uncertainty: 'Whether Slice 1a (`b427430de`) clears Paper VM `store_stalled` past minute 10 on its own or needs Slice 1b (`SnapshotCache`) too; whether Slice 2 shadow router proves `would_open + would_feed >= distinct stories published` with zero false merges before Slice 3 flips routing; whether K9 lane-CI hits >= 0.02 Brier improvement on Dec 24.'
    next_observation: 'Run `scripts/check-live-paper-health` on `b427430de` immediately post-deploy and past minute 10 (settling claim 20261222T0448Z), then review/train/deploy Slices 1b + 2 and inspect live shadow-router logs before Slice 3.'
  blocker_or_risk: 'Paper VM stability and single-router cutover (Slices 1a-3) gate resuming feature waves under the P0 Deploy-Interrupt Rule; device/simulator QA for 1.1 PiP/YouTube fixes, 1.2 unfolding transclusion/chat, 1.3 Takes/Magazine, and K21 O2-O4 cold onboarding waits for owner morning QA; Matrix VMs built not deployed; Android parked.'
  next_action: '1) Prove Slice 1a (`b427430de`) live via `scripts/check-live-paper-health` and settle claim 20261222T0448Z; 2) review, train, and deploy Slices 1b + 2 and verify live shadow-router logs; 3) implement, 2-seat RED-review, d@e-prove, and deploy Slice 3 (`capture_router.go` + 1-source host search + `capture_ready.go`) + drain legacy `management_task` queue; 4) execute Slice 4 deletion sweep and Slice 5 (`webxtract` pure-Go `html2+` + deterministic `ProduceBeatIndex`/v2 story Textures); 5) return to morning QA & Autoradio 1.2 TestFlight archive.'
receipts: []
---

# The campaign

The campaign is the standing list of missions. It does not end. An
orchestrating agent may change; this file and the station files carry the
state across.

Run it with `/goal docs/definitions/choir-campaign.md`.

## P0 Health Gate (owner, 2026-12-21)

Before starting any new feature wave, and after every deploy (and after the
minute-7 sweep when guest runtime changed), run
`scripts/check-live-paper-health`. A `P0 BROKEN: ...` result is a P0: stop
feature waves immediately, profile the live Paper VM, fix or revert, deploy,
and prove recovery with `scripts/check-live-paper-health` before resuming
feature work. Never deploy a new feature wave past a broken paper.

## Abstraction levels

The overnight tracks are not independent. They stack in five levels, and each
level's live proof rests on the one below it. A track names its level; work at
a higher level does not start by working around a broken lower one.

- **Level 0, substrate and identity.** The Autoputer computer, the Go/Yaegi RLM
  kernel (desks, beats and sub-beats are all RLMs), the Store B object graph
  behind corpusd, and the Texture revision hash as **one identity for code and
  data**. Stations: K9 (the world-machine engine), K15 (sparse beats on K9's
  hypergraph). Nothing above is live while K9's WM5-WM8 gaps stand.
- **Level 1, thin-client contracts and the four-stroke Autoradio desk.** K17 `S2`
  (the server programme, queue and speech API that thin clients, the Kobo first,
  consume); K14 (the Autoradio four-stroke desk that answers user messages);
  K19 (`choir.texture_doc.v2` and its Exact shapes, in-cell `TextureBegin` and
  `Check`) and K19 `T0`, the management backlog fix that unblocks the paper.
- **Level 2, interactive surfaces: mobile Exact, Kobo `kobo-choir`, web.** K18:
  the Gzhel-signalled horizontal swipe (`Up Next` and `Heard`, a layout per
  section) in place of the card stack, the Simplex opening a menu, and a
  full-screen Chatbox with text plus both voice modes (dictation and live
  voice) over the `<2B` local model, the Autoradio cloud desk, multi-agent and
  hybrid-encrypted Matrix addressing, and Scripta as a thin client of Choir.
  K17's Kobo surfaces and K13's Exact 3 cutover sit here too.
- **Level 3, onboarding and model configuration.** Sequenced **right after the
  thin client works**, not deferred indefinitely (owner's refinement, 2026-12-20;
  see the ruling in this file and [big-picture.md](../big-picture.md)).
  Onboarding is the ultimate fallback and the **live integration test** of the
  Level 1/2 pieces: the Autoradio four-stroke desk, the Chatbox in text and both
  voice modes, and **programmatic Texture onboarding**, an interactive Exact
  Texture survey where a person selects interests and slides each left or right
  for a tactile intensity, using the same Gzhel horizontal-swipe primitive as
  K18. Model configuration (K13) goes with it. Not yet a station: it gets one when
  its goal file is written.
- **Level 4, Autocapital.** K20: shadow metering of compute cost and source
  attribution (K9 and Law L9 supply the attribution), then the contributor
  thin-client voice pool and a double-entry ledger behind the voice-is-biometric
  wall, then the source-provider portal. Payouts wait for an owner ruling and
  counsel.

K16 (Image Corpus and the Distribution Desk) serves Levels 2 and 4 through the
Seam 2 and Seam 3 contracts below; it is the media-team engine for the marketing
launch.

## Active

Work that is being done and has a real next step, coordinated under the
**December 2026 → February 2027 horizon** in [big-picture.md](../big-picture.md)
and [Universal Texture as Agent Context & Yaegi–Exact Bridge](../design/universal-texture-agent-context-and-exact-bridge-2026-12-21.md).

- **K9 (Level 0), World-Machine Learning Engine & One-System Consolidation:**
  [World-machine learning engine](choir-world-machine-learning-engine-2026-12-16.md).
  WM0/WM1/WM4 proved; 7-day lane-CI clock armed on d@e (scores Dec 24);
  K9/K15 beats/entities/prominence (`7cc8e2d1f`), Paper OOM rescue (`b98274107`),
  P0 live paper health gate (`d5516f593`), zero-rescan emergent beats +
  `readConns=12` (`015cc0a6c`), and Slice 1a indexed trajectory runs +
  write-gen story-index cache (`b427430de`, deploying) landed. In flight:
  Slices 1b–5 consolidating capture routing onto ONE pipeline (`webxtract html2+`
  → Store B `capture_ready.go` → `event_layer.go` + 1-source host search →
  `capture_router.go` → Texture/Beat RLMs) and deleting the competing legacy
  routers.
- **K16 (Level 2/4), Imagery and Automated Media Team:** [Image Corpus and Automated Media Team](choir-imagery-automated-media-team-2026-12-19.md).
  **NOT YET VISIBLY LIVE (`0/60` front stories on `choir.news` / Autoradio 1 as
  of 2026-12-22):** `16266fe7d` stopped automatic AI story images and filters
  all 95 existing `ai_generated=true` rows out of reads; `0` non-AI real photos
  are attached yet. Web/Autoradio rendering (`3ed077fd7`) and M2
  Wikidata/Commons `EntityVisual` + `WikiQuery` + `BlockFigure` (`9b96ec274`)
  are landed in code, but live non-AI real-photo attachment still needs to be
  wired and verified visible on `choir.news` and Autoradio 1. Distribution
  drafts remain gated behind owner approval and `DISTRIBUTION_*` credentials
  (January dogfood track).
- **K18 (Level 2), Autoradio:** [Gzhel surfaces and full-screen chat](choir-autoradio-gzhel-chat-scripta-2026-12-20.md)
  *(Scripta tabled 2026-12-22: chat inside Autoradio 1 and `choir.news` Exact
  apps covers it)*. **Autoradio 1 v1.1 LANDED on the App Store** (2026-12-21).
  Landed on `origin/main` since v1.1: 1.1 PiP visual-guard + one-tap YouTube
  autoplay/PiP (`b1caa7786` + `f11221a59`), M3 unfolding transclusion & 3-mode
  chat (`3cf677235`), G2b server learned reprompt (`c3b1db8f7`, RED), Takes
  Apple 1.2 Report/Block (`7af87cc90`, `bb579581b`), 1.3 Magazine (`9967fc13f`
  + `3d252900b` + `e06f19758`, live HTTP 200 1.60s), Wave 6A G3 multi-agent
  chat routes `/api/chat/*` + `SubmitPromptBar` (`be2379aae`, RED), and Wave 6B
  `choir.news` Exact Web WIMP W0 (`7c522c545`) — all with zero non-voice native
  growth (30 files / 2,760 lines / 12 names). Next: morning QA + TestFlight 1.2
  archive (with K21 Free Tier & Onboarding integrated), G3 mobile/web chat loop,
  and 1.3 hybrid-encrypted Matrix chat (G4).
- **K19 (Level 1), Autopaper and Texture:** [Textures are Exact and the Yaegi RLM](choir-textures-exact-yaegi-rlm-2026-12-20.md).
  T0–T5 (`71da8a1c2`..`4904d0323`, `deskprotocol` `25.0.0`), M2 Research REPL
  `24.0.0` (`9b96ec274`), SQLite `readDB` + O(1) `rlm_inbox_cursor`
  (`da886f7dd`), WAL actor-log read pool (`868fc6020`), zero-rescan emergent
  beats (`015cc0a6c`), and Slice 1a indexed trajectory runs + write-gen
  story-index cache (`b427430de`, deploying) are all landed. Next: finish
  Slices 1b–5, wire deterministic `ProduceBeatIndexAt` + v2 story Textures, and
  Yaegi–Exact `TextureCheck`.
- **K21 (Level 3), Free Tier & Onboarding:** [Free Tier and Onboarding](choir-free-tier-and-onboarding-2026-12-21.md).
  All four stations (O1 no-VM free-tier host split `c0d4f149a`, O2 device-aware
  model selection `889b502c5`, O3 signed-out local voice turns `17860f959`, O4
  Exact Texture onboarding survey + state carry `f9cc43e6c`) are landed on
  `origin/main`. Next: staging zero-VM drill + slim-simulator cold onboarding
  QA tour.
- **K17 (Level 1/2), Kobo thin client:** [Kobo thin-client and two-way Autoradio](choir-kobo-thin-client-and-autoradio-2026-12-20.md).
  S0 (`67ce8fae5`), S2 (`/api/autoradio/thin/*` + `internal/speechcache`,
  `7ee91f68d`), and HTML story attrs (`cf7c9835d`) are live on staging. Kobo
  N365 runs `kobo-choir` Newspaper Mode V1 with inline links, persistent 5-slot
  bottom bar (`Prev|Stories|Related|Radio|Next`), horizontal swipe paging/back
  gestures, custom `kobod`, and auto-update off (`yusefmosiah/oboe` `2485bd374`).
  Still open on S3: on-device server speech playback, `/thin/queue` paging +
  ETag/304, and V0 clip relocation.
- **K20 (Level 4), Autocapital:** [compute credits matched to the sources Autopaper cites](choir-autocapital-compute-source-credits-2026-12-20.md).
  **C1** (shadow metering + pure source attribution + report CLI) landed at
  `18bfa7b36` and is live on Node B (`87/87` exact-match rows against
  `go-choir-gateway`, zero errors, zero payouts). Next: trailing-epoch report
  for owner top-20 reading; C2/C3 wait behind C1 numbers + counsel.
- **K14 (Level 1):** [Autoradio four-stroke desk and listener learning](choir-autoradio-desk-learning-2026-12-19.md).
  Mirror of `desk:autoradio` events into the listener's K9 hypergraph landed
  (`0f9616f8e`); the desk promotion and listener learning stations are pending.
- **K13 (Level 2/3):** [Exact 3, the Simplex and local voice](choir-exact3-simplex-local-autoradio-2026-12-19.md).
  The continuous Metal Simplex (`simplex.bin`) landed; the Exact 3 cutover is
  blocked on the runtime boundary; model configuration and onboarding come
  after the thin client works (Level 3).
- **K15 (Level 0):** [sparse adaptive beats and Choir/OSS reporting](choir-sparse-beats-sandbox-reporting-2026-12-19.md).
  The sparse beat lifecycle, the `github_repo` provider and the `oss-reporter`
  desk landed; live beats in d@e are still 0 (see K9).

## Incomplete or unproved live

Landed in code is not live. These need an explicit unblock before they are
called working, and no one should build on them as if they ran.

- **K16, Visible Real Story Images & Distribution Desk.** [The goal file](choir-imagery-automated-media-team-2026-12-19.md).
  *Verified 2026-12-22 on live `choir.news` + Node B Postgres:* **`0/60` front
  stories currently have visible images** (`16266fe7d` disabled automatic AI
  story images and filters all 95 existing `ai_generated=true` rows out of
  reads; `0` non-AI attachments are live yet). Web/Autoradio rendering
  (`3ed077fd7`) and M2 `EntityVisual`/`WikiQuery`/`BlockFigure` (`9b96ec274`)
  are landed in code but not yet producing live visible photos on stories.
  *Also gated:* `199` `distribution_drafts` remain in `pending_approval` with
  `0` published until the owner issues an approval act and provides
  `DISTRIBUTION_*` credentials (January dogfood track).
- **K9, WM2/WM3/WM5-WM8 live gaps.** [The goal file](choir-world-machine-learning-engine-2026-12-16.md);
  landed and drilled on d@e with defects recorded in its ledger. The paper VM
  management-queue root cause landed in K19 `T0` (`71da8a1c2`, proved live on
  Node B paper VM), but d@e still has unproved live beats, prominence events in
  `scores.json`, and settled carry chains, plus stale self-dev ops and My
  notebook edit 409. The 7-day lane-CI Brier clock runs to 2026-12-24T04:02:10Z.

## Next

- **Immediate (2026-12-22 overnight platform consolidation — One Optimal System):**
  1. **Slice 1a (`b427430de`, deploying):** prove live Paper health past minute 10
     via `scripts/check-live-paper-health` and settle claim `20261222T0448Z`.
  2. **Slices 1b + 2 (building in parallel):** detached write-through
     `SnapshotCache` + skip dead ingest surprise routing (1b, Sonnet 5.6) and
     `event_layer.go` strict Law L9 `PublisherKey` + unmapped neighbor recall +
     shadow-router logging + single-batch `wm_bundle` commits (2, DeepSeek).
     Review, train, deploy, and inspect live shadow-router logs.
  3. **Slice 3 (RED, 2 review seats, d@e-proved before flip):** single
     `capture_router.go` fed by Store B `capture_ready.go` + 1 crash-safe,
     loop-proof host web search per promising single-outlet event (zero LLM
     session, learned pacer only) + shared provenance resolver + widen Texture
     lane + drain legacy `management_task` backlog.
  4. **Slice 4 (Deletion):** delete competing legacy routers (`intake_labels.go`,
     `intake_job.go`, `intake_shadow.go`, `intake_overrides.go`, `arrival_task.go`,
     `management_opening_page.go`, `management_candidates.go`, intake
     `management_tasks`) while preserving replay decoders.
  5. **Slice 5 (Pre-Jev extraction & v2 Textures):** pure no-cgo Go port of MIT
     `taehnkim/webxtract` (`tiny.bin`, `html2+`, `docs/reference/WEBXTRACT.md`)
     feeding Store B vectors, BM25, `entitytext`, and `event_layer`; wire
     deterministic `ProduceBeatIndexAt` + v2 story Textures.
- **Rest of December (morning QA + App Store 1.2–1.5):**
  Owner QA pass on 1.1 PiP/YouTube fixes, 1.2 unfolding transclusion/chat,
  1.3 Takes/Magazine, and K21 O2–O4 cold onboarding; TestFlight 1.2 archive;
  K18 G3 mobile chat client + G4 hybrid-encrypted Matrix VMs; Yaegi–Exact
  `TextureCheck` & Texture-as-agent-context substrate; K17 S3 Kobo server
  speech playback; K20 C1 trailing-epoch top-20 report; and K9 7-day lane-CI
  Brier scoring after `2026-12-24T04:02:10Z`.
- **Interactive HTML surfaces (prototype for future Choir-desk Exact Textures):**
  [Campaign, Big Picture & One-System Architecture](../design/choir-campaign-big-picture-and-architecture.html).
- **January (dogfood on owner/Choir first):** 24/7 interactive Exact+FFmpeg
  broadcast streaming on dedicated encoder hardware (arriving in 1–2 weeks;
  [sizing research](../design/autoradio-broadcast-stream-research-2026-12-21.md)),
  Apify/social beats (X "Characters" AI Discourse Beat, TikTok
  reading/clipping/streaming), and owner-approved K16 `DISTRIBUTION_*`
  dogfooding.
- **By February:** turn-key org automated comms package (custom ingest →
  continuous text/audio/visual briefs → two-way prompt/Texture control →
  automated outbound comms), multiway social Autoradio, private
  hybrid-encrypted human user chat, and "Texture all the things".

## Graduated

Complete stations and what shipped on 2026-12-19 and 2026-12-20 are in
[the change entry of 2026-12-20](../changes/2026-12-20-campaign-advancement-and-rename.md)
(K10, K11, K12; Shows slices 1d and 2 and the YouTube grant; clickable `/privacy`
and `/terms`; ClipLocator wired with three edge cases hardened and Build 21;
K17 `S0`; the Simplex applied-art report). Earlier stations are in
[the entry of 2026-12-16](../changes/2026-12-16-campaign-streamlined-to-world-machine-and-docs-cleanup.md).

## Seam contracts

Three decoupling seam contracts keep the parallel tracks apart (owner roadmap
ruling of 2026-12-19, [big-picture.md](../big-picture.md)). Android is parked
until marketing readiness.

1. **Listener Feedback Event:** canonical append-only heard/skipped,
   clip-length, and reaction events emitted from the listener path; K14 learns
   from them and K16 consumes aggregates without coupling the phone schema to
   either consumer.
2. **Story/Segment Image Attachment:** stable image attachment refs on
   Autopaper/Texture stories and Autoradio segments/clips, consumed by Texture,
   Autoradio, Build 12 Dynamic Island, and Social without coupling generation
   to any surface.
3. **Take & Distribution Draft API:** a draft plus supervised-approval API for
   a take and its channel targets, decoupling recording/publishing in K13/K14
   from K16's channel adapters behind an audit trail.

The owner's 2026-12-20 principles ([big-picture.md](../big-picture.md),
"Architectural principles (owner, 2026-12-20)") set the product sequence
**Autoputer → Autopaper → Autoradio → Autocapital**; getting Autoradio solid is
the proof positive.

## What is not yet a mission

Each row is a need from the version table in
[big-picture.md](../big-picture.md) with no goal file yet. A row becomes a
station when its file is written. The order is the version that first needs
it.

**2026-12-21 horizon tracks not yet authored as standalone stations** (captured
in [big-picture.md](../big-picture.md),
[Universal Texture as Agent Context & Yaegi–Exact Bridge](../design/universal-texture-agent-context-and-exact-bridge-2026-12-21.md),
and [24/7 Broadcast Stream Research](../design/autoradio-broadcast-stream-research-2026-12-21.md)):
(1) Yaegi–Exact `TextureCheck` & Texture-as-agent-context substrate,
(2) January dogfood 24/7 interactive Exact+FFmpeg broadcast stream on dedicated
encoder hardware + Apify/social beats (X "Characters" AI Discourse Beat, TikTok
reading/clipping/streaming), (3) February turn-key org automated comms package
and private hybrid-encrypted human user chat, (4) Visual Texture (`rothko_field`)
surface algebra (gated behind mobile compute-bounds research), and (5) Markets
financial data feeds (foundations-first later).

**Order, owner, 2026-11-28:** "I'm looking to get the infrastructure changes
(eg node a as choir infra; mike and builder/lander as a vm) happening after
exact, before we return into fixes and feature for autoradio". So the two
host rows marked 1.4 below (service VMs and Node A as a host; the builder,
the lander and Mike as their first tenants) are the next mission to author
after the move to Exact, ahead of the 1.1 row "the app made nice". On
2026-12-01 the owner moved it up again: "I think we can do the infrastructure
work now while other stuff is blocking on decisions." That
mission is authored as K4,
[infrastructure after Exact](choir-infrastructure-after-exact-2026-11-28.md). The lead's
reading, not yet confirmed: the version numbers stay as the table of what
each version needs; only the order of work changes. Before Node A changes
role, [big-picture.md](../big-picture.md) names three things: the backup
target moves to a third place, Node A's config moves out of the Mike
repository, and the two workstations that hold account data are decided.

**The stage of 2026-12-08.** The owner's direction of that day
([hosts](../design/owner-direction-three-hosts-and-a-minimal-home-2026-12-08.md),
[Autopaper and learning](../design/owner-direction-autopaper-scale-and-learning-2026-12-08.md))
is authored as three stations: K6 durable hosts, K7 the newsroom (was Autopaper
at scale) and K8 the Autopaper object graph (was learning and trust). Redrawn
on the night of 2026-12-08 after the owner made the corpus graph primary:
prerequisites (K7), then the graph and trust (K8), then tokens and sources (K7,
last). Rows below that they cover are annotated in place and
kept, because each is covered in part. Not covered by any of them and still
rows: intake out of the paper's computers beyond K7's later station, capture
bodies to object storage as the truth, publisher feeds and an
organisation's private scope.

| Needed by | Mission to author | Kind of work |
| --- | --- | --- |
| 1.1 | finish the move to Exact on the latest Exact, with a signed-out turn that completes on the phone | phone |
| 1.1 | the app made nice, deeper on-device models, the onboarding interview | phone |
| after infrastructure | the conversation logic beside the voice in Exact (turn policy, hands-free state, the turn pipeline, model choice, deck rules; the old X9 to X15), as later stations of the Exact mission | phone |
| after infrastructure; in part K8 since 2026-12-08 ([learning and trust](../archive/definitions/choir-learning-trust-2026-12-08.md) takes the radio desk's trust stroke, the edition and the paper's first scores; delegation as a protocol act and the capture desk are not in it) | the learning system for the paper and the radio: delegation as a protocol act, the capture desk in shadow and then in charge, the root as designed (the old G3 to G6); turn records, the measure and the offline results E4 and E5, which are on an unmerged lane (the old R1 to R3) | server |
| after infrastructure | the voice pipeline's unbuilt parts: model end of turn, echo handling, the quick local decision, the served model list (the old V3 to V6, V10), and a phone proof of the models already on main | phone |
| after infrastructure | testers and a release an agent runs (the old P7, P9) | phone, App Store |
| when the disk next presses | a store budget: the snapshot captured in one pass, restore inside its budget, the deploy floor (the old S3 to S9) | host |
| 1.2 | takes and social: record on a phone, publish from the person's computer, screen, respond, permalinks | phone and server |
| 1.2 | a price and a way to pay | server, phone, App Store |
| now | the platform's secrets vault (owner, 2026-12-01: "The vault is key infra. Choir needs that too anyway. Both vaults.") | host |
| 1.2; a station since 2026-12-08: K6, [durable hosts](choir-durable-hosts-2026-12-08.md), stations B1 to B3 (restic to object storage from both servers, and a restore drill) | backups in a third place | host |
| 1.3 | discovery: search, explore, podcast explore, the first recommender | phone and server |
| now | alerts by mail to the owner when a provider refuses payment, a backup misses a night or a health check fails (owner, 2026-12-01) | host |
| next iPhone build | alerts as push notifications in the app (owner, 2026-12-01) | phone and server |
| 1.3 | monitoring as a desk, with public figures; the two monitoring apps in the Choir desktop rewritten as one, with the status view in it (owner, 2026-12-01: "We have 2 and they both suck") | server |
| 1.3; a station since 2026-12-08: K8, [learning and trust](../archive/definitions/choir-learning-trust-2026-12-08.md). The owner, 2026-12-08, named what is learned: "do-say scores for entities and sources". The kept model of the world that a settled claim adds to is its later station C1 | Autopaper's lesson and trust strokes: a kept model of the world that a settled claim adds to, and a per-source weight moved by outcomes that decides which sources enter the context (owner, 2026-11-27; start from docs/design/autopaper-learning-materiality-2026-11-04.md) | server |
| 1.3 | (done 2026-12-16) durable owner statements distilled from retired `docs/inbox.md` into `docs/operating-contract-rationale.md` and `docs/big-picture.md` | docs |
| 1.4 | service VMs; Node A as an independent host | host |
| 1.4 | the transcription and pictures services | host |
| 1.5 | the desktop app with computer use | desktop |
| 1.6; a station since 2026-12-06 (K5, superseded 2026-12-08) and now K6, [durable hosts](choir-durable-hosts-2026-12-08.md); a person's own machine as a host is its later station M1. Brought forward by the owner's ruling of 2026-12-02 ("Yes multihost goes before app work"), so it follows the infrastructure work and precedes the app phase; earlier weighing (2026-12-01: "maybe we should accelerate multi host, both additional server hosts and also Mac workstation host. Since this will enable zero downtime deployments") | the second-host rearchitecture: host record, writer lease, host key, state that moves; a Mac as a host | host |
| 1.7 | metering, one unit of account, credits | server |
| 1.8 | agentic red teaming | all |
| now | the people's credentials vault, ported from Mike to Go as a host service (owner, 2026-12-01, the same words) | host |
| 1.9 | an MCP client in the computer, driving a computer from outside | host and server |
| 1.10; in part K8 since 2026-12-08 (every message between desks passes the four checks, its station G10; the same rule across computers is K7's mailbox, N8). The engine in self-development and in documents is not yet a mission | the learning engine in everything | all |
| 1.11 | recalibration: a sample of what the document filter hides, read against outcomes | docs |

The second-host design starts early, in host-side lanes, because it is the
longest item and sets the date of 1.6.
