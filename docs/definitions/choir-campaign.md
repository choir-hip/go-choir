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
    note: 'PRIMARY ACTIVE MISSION (owner, 2026-12-16): the unified four-stroke world-machine learning engine (WM0-WM8) across one shared hypergraph primitive, bundled REPL strokes, Choir lane-CI + Methods live feedback, capture local-region compression, hierarchical Autopaper newsroom with multi-horizon prominence and Choir self-citation, and personal privacy / anonymous aggregate seam. Supersedes K7/K8 and the 4 parked Dec 9 SPINE.v3 lanes. As of 2026-12-21: WM0/WM1/WM4 proved; 7-day lane-CI clock armed and running on d@e (to 2026-12-24T04:02:10Z); K9/K15 live beat surprises/emergence, Store B capture-entity bridge, and platform-only prominence writes landed & deployed (`7cc8e2d1f`, Main CI `50894715413`); Capture Desk cutover & reversible legacy task supersede landed & deployed (`cb4a68cc4`, Main CI `50910008918`); SQLite `readDB` + O(1) `rlm_inbox_cursor` cache landed & deployed (`da886f7dd`, Main CI `50920850270`). Next: observe live d@e/paper beat/prominence counts and score the 7-day lane-CI clock on Dec 24.'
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
    note: 'ACTIVE PARALLEL TRACK 4 (owner, 2026-12-19): rights-clean Image Corpus + on-demand generation serving Texture, Autoradio, Build 12 Dynamic Island, and Social, and a unified Takes + Comms multi-platform distribution desk (X, Bluesky, LinkedIn, audiograms, newsletters) behind supervised approval with engagement metrics feeding back into K9. Powers marketing launch and is offered as a flagship paid product ("let Choir automate your own media team!"). Provides Seam 2 and Seam 3 contracts. LIVE PROGRESS (2026-12-21, measured on Node B + choir.news): gateway image pool (`gpt-6-luna`), `corpusd` front-page backfill (`2928cdf12`), and Slice A (`3ed077fd7`, Wikimedia Commons CC0/CC-BY/BY-SA sourcing ahead of AI generation + visible web/Autoradio article rendering & provenance captions) are all LIVE on staging (`60/60` front stories with `image_url`, `73` ready attachments, `0` failures, `HTTP 200` JPEG verified). Distribution drafts still await owner approval act and `DISTRIBUTION_*` credentials (January dogfood track).'
  - id: K18
    path: docs/definitions/choir-autoradio-gzhel-chat-scripta-2026-12-20.md
    readiness: executable
    status: working
    depends_on: []
    note: 'ACTIVE PARALLEL OVERNIGHT TRACK (owner principles, 2026-12-20): Autoradio UX primitives and Scripta unification. G1 (`12891f7c2`), G2a (`2269af8a8`), compact upward chat bar, scrollable headings + full-screen reading (`f22702d62`), `ClipLocator` DAI shift (`f047f9460`), Slice A story images (`3ed077fd7`), 1.1 polish + visual stage (`db46fdf43`), M3 unfolding transclusion & 3-mode chat (`3cf677235`), G2b server learned reprompt policy (`c3b1db8f7`, RED, live 401 auth verified), Takes Apple 1.2 UGC Report & Block backend + shared Exact UI (`7af87cc90`, `bb579581b`), and 1.3 Magazine (`section=opinion`, `9967fc13f` + `3d252900b` + `e06f19758`, proved live HTTP 200 in 1.60s with `responds_to`) are all LANDED on `origin/main` with zero non-voice native growth (30 files / 2,760 lines / 12 names; iPhone app compiled cleanly at `17860f959`, 2,982 Bun tests pass). Next: TestFlight 1.2 release archive when owner is ready, G3 cloud desk loop, and 1.3 hybrid-encrypted Matrix chat (G4).'
  - id: K19
    path: docs/definitions/choir-textures-exact-yaegi-rlm-2026-12-20.md
    readiness: executable
    status: working
    depends_on: []
    note: 'ACTIVE PARALLEL OVERNIGHT TRACK (owner principles, 2026-12-20): Textures ARE Exact and the Go RLM / Yaegi doubled down. T0 (`71da8a1c2`), T1 (`96996d703`), T2 (`50c9da6a1`), T3 (`051ba0b5b`, RED), T4 (`ddb5f04ed`), M2 Wikidata/Commons entity visuals + Research REPL `24.0.0` + `BlockFigure` (`9b96ec274`), Capture Desk cutover & atomic legacy task supersede (`cb4a68cc4`, RED), T5 recursive `beat.spawn` RLM & live `choir.texture_doc.v2` beat index (`79da54363` + `4904d0323`, RED, `deskprotocol` `25.0.0`), and SQLite `readDB` + O(1) write-through `rlm_inbox_cursor` cache (`da886f7dd`, eliminating the 20,646-row / 3.5s write-pool stall) are ALL LANDED on `origin/main` and deployed to staging (Node B + Node A). Next: observe live d@e/staging beat v2 revision + `write_pool` wait drop, and wire Yaegi-Exact `TextureCheck`.'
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
    note: 'DEDICATED MISSION (owner, 2026-12-21): Free Tier & Onboarding (Autoradio 1.4, target Dec 29). ALL FOUR stations (O1-O4) LANDED on `origin/main` (17860f959): O1 free-tier no-cloud-VM host admission split (`c0d4f149a`, RED, deployed & live 401 verified), O2 device-aware on-device model selection & storage-safe setup (`889b502c5`, deployed), O3 signed-out local voice turns & public-paper retrieval (`17860f959`, RED, 162 SwiftPM tests + real iPhone app compile ok, native boundary unchanged at 30/2,760/12), and O4 programmatic Exact Texture onboarding survey & signed-out/free-tier state carry (`f9cc43e6c`, deployed). Remaining proof: staging free-tier registration drill + slim-simulator cold onboarding tour.'
  - id: K17
    path: docs/definitions/choir-kobo-thin-client-and-autoradio-2026-12-20.md
    readiness: executable
    status: working
    depends_on: []
    note: 'ACTIVE OVERNIGHT MISSION (owner, 2026-12-20): make the Kobo N365 as useful as possible with Choir, Autopaper-first as a physical newspaper. S0 (fresh-first ranking `67ce8fae5`), S2 (thin-client `/api/autoradio/thin/*` + `internal/speechcache` `7ee91f68d`), and HTML story attrs (`cf7c9835d`) are LIVE on staging. Kobo N365 (`yusefmosiah/oboe` `2485bd374`, deployed & running on N365 with custom `kobod` and auto-update disabled): Newspaper Mode V1 with inline links, 5-slot persistent bottom bar (`Prev|Stories|Related|Radio|Next`), horizontal swipe paging & back gesture, and `/thin/programme` Autoradio view. Still open on S3: on-device server speech playback, `/thin/queue` paging + ETag/304, and V0 clip relocation. Level 1/2.'
start:
  captured_at: 2026-12-21T12:48Z
  source:
    canonical_ref: origin/main ddb5f04ed
    deploy_identity: 'staging serving ddb5f04ede193748dd95bce4337d6aa16c59e9c1 (activated 2026-12-21T12:45:47Z, Main CI 50801518831, Deploy to Staging Node B 156780963702 green); live Texture v2 bundle HTTP 200 (324,522 B); 59/60 front stories illustrated (78 ready corpus items, 0 failures)'
  what_is_true_now:
  - Autoradio 1 is on the App Store (approved 2026-11-25) and has no users yet; Build 22 `1.1 (509046)` is the latest TestFlight baseline, with scrollable headings (`f22702d62`), ClipLocator DAI shift (`f047f9460`), and Pure Exact story images (`3ed077fd7`) landed on `origin/main` for the next 1.1 build.
  - 'Correction, 2026-12-01: docs/big-picture.md is the plan on the owner''s word, replacing the roadmap, ACTIVE.md and the mission graph; the owner will revise it. Its version table is an order of emphasis and a map of what needs what, not a calendar.'
  - 'Live missions on 2026-12-21: K9 (the world-machine learning engine), K13-K16 (the 2026-12-19 parallel tracks), K17 (Kobo N365) and K18-K20 (the 2026-12-20 tracks), coordinated under the 2026-12-21 Dec-Feb horizon in docs/big-picture.md. K10-K12 are complete and graduated into docs/changes/2026-12-20-campaign-advancement-and-rename.md.'
  - 'Resolved live on 2026-12-21: Image Corpus is now live with 60/60 front stories illustrated (73 ready attachments, 0 failures) and Wikimedia Commons sourcing + web/Autoradio rendering deployed at 3ed077fd7; K19 T0 management queue slot/lane fix (`71da8a1c2`) and T1 cell telemetry (`96996d703`) are live on the paper VM. Distribution drafts still await owner approval act and `DISTRIBUTION_*` credentials (January dogfood track).'
  - 'Measured on 2026-11-27 (not re-measured): a landing takes 12.9 minutes at the median from push to staging serving it, the wait between queued lanes is a convention the deploy does not need, and the time before the push is recorded nowhere.'
  worktrees:
  - path: .lane/trees/big-picture
    status: clean
    class: goal_candidate
    owner: the lead of this session
    touch: goal_owned
    recovery: lane rm big-picture after it lands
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
  slice: 'Completed Waves 1-5 of the 10-day finish-strong Dec 21-31 campaign (`origin/main` at `17860f959`): Autoradio 1 v1.1 (Build 510786) WAITING_FOR_REVIEW; 1.2 core (M1 K9/K15 beats/entities/prominence `7cc8e2d1f`, M2 Wikidata/Commons entity visuals + Research REPL `24.0.0` + `BlockFigure` `9b96ec274`, M3 unfolding transclusion & 3-mode chat `3cf677235` + G2b server reprompt `c3b1db8f7`, M4 Rothko Fields + WIMP spike, Capture Desk cutover & atomic legacy task supersede `cb4a68cc4`, K19 T5 recursive `beat.spawn` RLM `79da54363`/`4904d0323`, SQLite `readDB` + O(1) `rlm_inbox_cursor` cache `da886f7dd`), 1.3 Takes Report/Block (`7af87cc90`/`bb579581b`), 1.3 Magazine (`9967fc13f` + `?section=opinion` `MATERIALIZED` CTE SQL fix `3d252900b`/`e06f19758` proved live HTTP 200 in 1.60s + export HTML SEO `ca9850bc0` proved live), and ALL FOUR stations of K21 Free Tier & Onboarding (`O1` `c0d4f149a`, `O2` `889b502c5`, `O3` `17860f959`, `O4` `f9cc43e6c`) are LANDED, deployed on Node B + Node A (through `e06f19758`), and verified with real iPhone compilation (`17860f959`, 137s, 2,982 Bun tests, 30/2,760/12 native ceiling unchanged).'
  source_ref: origin/main 17860f959
  deploy_identity: 'staging (Node B + Node A) serving e06f19758 (Main CI 50924793658, Deploy 157205864930 green; live staging proofs: ?section=opinion HTTP 200 in 1.60s with responds_to, export HTML canonical/OG/Twitter tags live, Takes/reprompt/compute auth boundaries 401 verified, front HTTP 200 0.37s); mobile-only K21 O3 at 17860f959 (iPhone compiled ok 137s, CI 50924832460 green); Autoradio 1 v1.1 Build 510786 WAITING_FOR_REVIEW on App Store Connect.'
  candidate:
    id: none
    state: none
    ref: none
    base: none
    digest: none
    scope: []
  conjecture:
    id: K-C1
    calibration_claim: 20261216T0746Z-world-machine-phase1-beats-base-rate-on-lane-ci
    claim: see K9 (WM-1, claim 20261216T0746Z-world-machine-phase1-beats-base-rate-on-lane-ci) and the K13-K20 station conjectures; this campaign file makes no separate claim of its own
    test: the K9 and K13-K20 station proofs
    edge: independence
    delta_o: one verified phase at a time with real receipts before locking the next; a station is not called live until its live counts are non-zero
    scope_if_supported: none of its own
    status: active
    evidence_refs: []
  decision:
    what: 'Campaign active list is K9 plus parallel tracks K13-K21 arranged in abstraction levels 0-4 and coordinated under the 2026-12-21 10-day 4-version finish-strong cadence (1.1 submitted -> 1.2 Paper/Radio/Living Textures -> 1.3 Takes/Magazine/Encrypted Chat -> 1.4 K21 Free Tier & Onboarding -> 1.5 Visual Radio & Choir-in-Choir) and the Dec-Feb horizon. Under Apple 2.5.2/4.7, DPLA 3.3.1(B), and Google Play rules, editorial Exact Textures and Visual Radio Exact visuals ship OTA (native declarative + zero-bridge sandboxed WebView stage), while novel AppAgents require App Review. Computational cinematography lives inside Autoradio (no separate "Autovision" product surface). K10-K12 complete and graduated; Android parked until marketing readiness.'
    kind: architecture
    status: settled
    evidence_ref: docs/big-picture.md
    owner_ratification_ref: owner rulings 2026-12-19, 2026-12-20, and 2026-12-21 (10-day 4-version cadence, K21 Free Tier & Onboarding, App Store Exact visual-stage boundary)
  belief:
    believed_state: 'Autoradio 1 v1.1 (Build 510786) is WAITING_FOR_REVIEW on App Store Connect. All planned 1.2 core slices (Capture Desk cutover, K9/K15 beats/entities/prominence, entity visuals + Research REPL + BlockFigure, unfolding transclusion & 3-mode chat + G2b server reprompt, K19 T5 recursive beat.spawn RLM, SQLite readDB + O(1) inbox cursor cache, Rothko Fields + WIMP spike, export HTML SEO), 1.3 Takes Report/Block + Magazine (`?section=opinion` proved live HTTP 200 in 1.60s), and all four K21 Free Tier & Onboarding stations (`O1`-`O4`) are landed on `origin/main` (`17860f959`), deployed through `e06f19758`, and verified with real iPhone compilation (137s, 2,982 Bun tests, 30/2,760/12 native ceiling unchanged).'
    main_uncertainty: 'Whether the armed 7-day K9 lane-CI window (to 2026-12-24) yields n >= 30 settled forecasts and >= 0.02 Brier improvement; real-device/slim-simulator memory peak for K21 O2-O4 cold onboarding; live paper-VM write_pool wait after `da886f7dd` + Capture Desk cutover; Apple holiday review turnaround on Dec 23-27.'
    next_observation: 'Staging drill proofs for K21 O1 (free sign-up = 0 VMs) and Capture Desk / `da886f7dd` paper-VM `write_pool` wait telemetry, slim-simulator cold onboarding + Autoradio 1.2 TestFlight archive readiness, 1.3 hybrid-encrypted Matrix chat (G4), and K9 lane-CI scoring on Dec 24.'
  blocker_or_risk: 'Device/simulator proofs for K21 O2-O4, Magazine, Takes Report/Block UI, and unfolding transclusion are still owed before cutting Autoradio 1.2/1.3/1.4 builds; Matrix service VMs (`nix/services/matrix-*.nix`) are built but not yet deployed; broadcast encoder hardware arrives in 1-2 weeks; Android stays parked.'
  next_action: 'Run live staging drills (K21 O1 free-tier zero-VM registration, paper-VM write_pool/Capture Desk telemetry, d@e K19 T5 live v2 beat), run slim-simulator cold onboarding + 1.2 feature tour under the Mac build lock, advance 1.3 hybrid-encrypted Matrix chat (G4) + choir.news Exact WIMP slice W0/W1, and score K9 lane-CI on Dec 24.'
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

- **K16 (Level 2/4), Imagery and Automated Media Team:** [Image Corpus and Automated Media Team](choir-imagery-automated-media-team-2026-12-19.md).
  Image Corpus is now **LIVE on staging** (`3ed077fd7`): gateway image pool
  (`gpt-6-luna`), `corpusd` front-page backfill (`2928cdf12`), and Slice A
  (Wikimedia Commons CC0/CC-BY/BY-SA real-image sourcing ahead of AI generation
  + visible web & Autoradio article rendering and provenance captions) serve
  `60/60` illustrated front stories (`73` ready attachments, `0` failures).
  Distribution drafts remain gated behind owner approval and `DISTRIBUTION_*`
  credentials for the January dogfood track.
- **K18 (Level 2), Autoradio:** [Gzhel surfaces, full-screen chat and Scripta unification](choir-autoradio-gzhel-chat-scripta-2026-12-20.md).
  **G1** (`12891f7c2`), **G2a** (`2269af8a8`), scrollable Paper/story headings
  and tap-to-toggle full-screen reading (`f22702d62`), `ClipLocator` DAI
  file-growth shift (`f047f9460`), Slice A Pure Exact story images
  (`3ed077fd7`), and Autoradio 1.1 Polish (`Imported documents` loading
  skeleton + `Files` cache) & segment-paced Radio Visual Stage (`db46fdf43`,
  Seat 2 Sonnet CLEAR, Main CI `50798076645`) are all landed on `origin/main`
  with zero new native code; `qa-mac` verified ready at `ddb5f04ed` (`contract
  build []`, 2,827 Bun + 16 Exact web + 46 SwiftPM tests pass). Next:
  TestFlight Build 23 archive, G2b and G3 (both red).
- **K19 (Level 1), Autopaper and Texture:** [Textures are Exact and the Yaegi RLM](choir-textures-exact-yaegi-rlm-2026-12-20.md).
  **T0** (`71da8a1c2`), **T1** (`96996d703`), **T2** (`50c9da6a1`), **T3**
  (RED, `051ba0b5b`), and **T4** (native Exact & web renderer for all 9
  `choir.texture_doc.v2` blocks, `ddb5f04ed`, Seat 1 DeepSeek CLEAR, Lane CI
  `50798742088` 36/36 green, Main CI `50801518831` + Deploy `156780963702`,
  live HTTPS Texture bundle verified) are all landed on `origin/main`. Next:
  paper-VM SQLite `write_pool` contention fix, Yaegi–Exact `TextureCheck`
  bridge & Texture-as-agent-context substrate, and T5 recursive `beat.spawn`
  RLM.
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

- **K16, Distribution Desk (outward publishing).** [The goal file](choir-imagery-automated-media-team-2026-12-19.md).
  *Resolved on 2026-12-21:* Image Corpus generation, Wikimedia Commons sourcing,
  front-page backfill, and visible web/Autoradio rendering are now LIVE on
  staging (`60/60` illustrated front stories, `73` ready attachments, `0`
  failures at `3ed077fd7`). *Still gated:* `199` `distribution_drafts` remain
  in `pending_approval` with `0` published and `0` takes until the owner issues
  an approval act and provides `DISTRIBUTION_*` credentials (sequenced for the
  January dogfood track).
- **K9, WM2/WM3/WM5-WM8 live gaps.** [The goal file](choir-world-machine-learning-engine-2026-12-16.md);
  landed and drilled on d@e with defects recorded in its ledger. The paper VM
  management-queue root cause landed in K19 `T0` (`71da8a1c2`, proved live on
  Node B paper VM), but d@e still has unproved live beats, prominence events in
  `scores.json`, and settled carry chains, plus stale self-dev ops and My
  notebook edit 409. The 7-day lane-CI Brier clock runs to 2026-12-24T04:02:10Z.

## Next

- **Rest of December:** paper-VM SQLite `write_pool` contention fix
  ([problem record](../problems/management-task-queue-backlog-2026-12-20.md)),
  K19 `T5` (RED, recursive `beat.spawn` RLM authoring the first live v2 beat),
  Yaegi–Exact `TextureCheck` & Texture-as-agent-context substrate
  ([design](../design/universal-texture-agent-context-and-exact-bridge-2026-12-21.md)),
  TestFlight Build 23 archive (`archive-store.sh`) for Autoradio 1.1, K17 `S3`
  Kobo on-device server speech playback, K14 `R1` Autoradio four-stroke desk,
  K18 `G2b`/`G3` (red), Level 3 onboarding Texture survey + model config, K20
  `C1` trailing-epoch top-20 report (`16,079` live shadow-meter rows ready),
  and K9 7-day lane-CI Brier evaluation after 2026-12-24T04:02:10Z.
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
