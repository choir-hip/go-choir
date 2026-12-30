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
  - id: K26
    path: docs/definitions/choir-exact-mobile-and-release-2026-12-27.md
    readiness: executable
    status: working
    depends_on: []
    note: 'PRIMARY ACTIVE MISSION (owner 2026-12-27). Desktop windowed mode and complete in-client app workflows are required for M3. Learn through Texture experiments. Preserve workflows and improve layouts. After M3 ship clean Exact 3 as the sole client at choir.news in M3.5. Polish there before Android release. Apple released iOS 1.2 build 520275 on December 28. Storefront checks passed in the US, UK and Canada. Clean Exact 3 is active. M1 acceptance stays open (carrier feasibility only); M2 disposable fixture experiments are working on the sanitized carrier bundle docs/evidence/exact3-carrier-2026-12-27/README.md.'
  - id: K27
    path: docs/definitions/choir-persistent-newsroom-2026-12-27.md
    readiness: executable
    status: working
    depends_on: []
    note: 'Active in parallel with K26 under the ratified 3-Wave Unified 3-Cast + System 1 (Jev) + Learned Ontology plan (docs/design/unified-three-cast-desk-network-2026-12-30.md). UPDATE 2026-12-30: Wave 1 milestones landed on origin/main: real 4-horizon Texture prominence with zero synthetic 0.5 defaults (e936341bd7, live on Paper), Slice 1 pre-story persistent Subbeat Research + choir.three_cast.v1 + cross-desk REPL choir.ReadDeskCast (93dbafc63f, protocol 29.0.0, epoch 130), and Slice 2b-1 Store B choir.front_edition + predecessor CAS + pinned public Front serving + live Choir Desk v4 graph (af4cd4cf2c). Next: Slice 2b-2 live Beat (beat:<slug>) and reader-isolated Front (front:front) 3-cast RLM desks exporting Front and beat ordering; Wave 2 Capture Learning Desk owning System 1 (Jev) + G1 global events + G6 Claim/Do-Say + OntologyConcept shadow learning; Wave 3 unified hypergraph traversal.'
  - id: K9
    path: docs/definitions/choir-world-machine-learning-engine-2026-12-16.md
    readiness: executable
    status: working
    depends_on: []
    note: 'Continuing learning mission (previous primary, 2026-12-16): the unified four-stroke world-machine learning engine across one shared hypergraph primitive. As of 2026-12-22 14:15Z: WM0/WM1/WM4/WM9 proved; the 7-day lane-CI clock on d@e scores after 2026-12-24T04:02:10Z. LIVE on origin/main: prominence front loop (`0253e6a3d`; 12/30 front stories with `prominence: 0.5` at 12:46Z, 0 `friedrich-merz` sweep errors, claim 20261222T0745Z true), Paper disk relief (`ae6e46e72`, disk effect unscored), Choir Desk v0 (`b5328d527`), and `cmd/choir` default-computer selection (`e1d4d29e8`). UPDATE 17:09Z: WM10 + TE1 landed solo (`bcca62ac9`, red) and a boot-time stall it introduced was fixed (`d0ae2c171`, `wm_newsroom_bootstrap` 10ms); both deployed, `LIVE PAPER HEALTH: OK`, 0 legacy `management_task` intake runs, 22/30 front stories with prominence. UPDATE 2026-12-23 01:28Z (6d7410ff0): flushes restored (e2f03a868); duplicate-story prevention, version-churn control and empirical Research-gap odds are deployed (df56acf26, 23c71437b, 9ce406f95). Next: measure learning across desks and whether duplicates stop. UPDATE 2026-12-23 09:45Z (14d829f50): WM11 deleted the legacy intake routers (b22cb0f3f); router throughput and origins fixed (58c3ce73b: route_ms 26.3 min to 29-80s, jev_ms 7.3 min to 11-168s); total intake closure (c7eacfe5f) swept all 1,508 retired intake tasks to remaining=0; corroboration searches run off the router guard (9d6372feb). Paper funnel on 09668398b over 79 min: captures=454 events_routed=323 corroboration_started=40 found=40 two_outlet_ready=8 texture_started=8 distinct_published=22 (16.7 distinct stories/hour), 0 OOMs, 0 open alerts. Desk learning against throughput is still to be measured. UPDATE 2026-12-25: paper-train-3 (`b21829d33`, deployed 32fe2e29a803) cut minute-11 total alloc_space 140.30 -> 55.84 GB (2.51x), live heap 1,558 -> 898 MB, detectEmergentBeatsIndexed 39.81 -> 2.36 GB (16.9x), ProminenceCheck 0.024%; claims 20261225T0704Z false and 0717Z true settled. P0 OOM risk remains in `textureSourceSetRetirePlan` (2.44-3.03 GiB during StartTelemetryRetirement); `lane/texture-retire-streaming` streaming fix is both-seat ACCEPT and waiting on CI/P0 slot. Next: land streaming fix, profile Wave P3 (`IngestCapturesBatch`/copyMaps, `json.literalStore`), measure distinct useful stories/hour and desk learning, and add K25 vision/podcast adaptive prioritization.'
  - id: K13
    path: docs/definitions/choir-exact3-simplex-local-autoradio-2026-12-19.md
    readiness: drafted
    status: parked
    depends_on: []
    note: 'The K13 migration remains parked. K26 owns clean Exact 3 replacement.'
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
    note: 'ACTIVE PARALLEL TRACK 4 (owner, 2026-12-19): rights-clean Image Corpus + on-demand generation serving Texture, Autoradio, Build 12 Dynamic Island, and Social, and a unified Takes + Comms multi-platform distribution desk (X, Bluesky, LinkedIn, audiograms, newsletters) behind supervised approval with engagement metrics feeding back into K9. Powers marketing launch and is offered as a flagship paid product ("let Choir automate your own media team!"). Provides Seam 2 and Seam 3 contracts. LIVE REALITY (2026-12-22, measured on live choir.news & Node B Postgres): 0/60 live front stories currently show visible images. Earlier AI-illustrated backfill (60/60) was intentionally disabled in `16266fe7d` (owner ruling 2026-12-21: no automatic AI illustrations on Autopaper stories; all 95 existing `ai_generated=true` rows are filtered from story reads, and `StartImageCorpus` no longer runs background AI backfill). Real-photo replacements — M2 Wikidata/Commons `EntityVisual` + `WikiQuery` + `BlockFigure` (`9b96ec274`) and web/Autoradio rendering (`3ed077fd7`) — are landed in code, but 0 non-AI attachments are live yet. Next: wire non-AI-only real photo attachment / Research `EntityVisual` + `BlockFigure` publishing so real photographs are visible on choir.news and Autoradio 1. Distribution drafts remain gated behind owner approval act and `DISTRIBUTION_*` credentials (January dogfood track). UPDATE 2026-12-22 14:15Z: WM12 Slice A (`78d8d7bd1`) is landed and live, but 0/30 front stories show an image because only 7 of 13,029 live entities carry a `wikidata_id`. WM12 Slice A2 (`03bb7ec31`, positive `P31` allowlist and case-sensitive acronyms) is landing on Train 1, not yet on origin/main. UPDATE 17:09Z: A2 is live; 4 to 5 of 30 front stories serve a real Wikimedia Commons File photo, none AI-generated. Known quality gap: an entity''s P18 picture can be a poor choice (DoorDash shows a race-track cleanup truck, not a logo).'
  - id: K18
    path: docs/definitions/choir-autoradio-gzhel-chat-scripta-2026-12-20.md
    readiness: executable
    status: working
    depends_on: []
    note: 'ACTIVE PARALLEL OVERNIGHT TRACK (owner principles, 2026-12-20; updated 2026-12-22: Scripta is tabled — getting chat working well inside Autoradio 1 and choir.news Exact apps covers it): Autoradio UX primitives and unified chat. Autoradio 1 v1.1 LANDED on the App Store (2026-12-21); immediate 1.1 QA fixes (hide PiP on visual-less segments + one-tap YouTube autoplay/PiP UX, `b1caa7786` + `f11221a59`) are landed on `origin/main`. Also LANDED: G1 (`12891f7c2`), G2a (`2269af8a8`), scrollable headings + full-screen reading (`f22702d62`), `ClipLocator` DAI shift (`f047f9460`), Slice A story image rendering (`3ed077fd7`), 1.1 polish + visual stage (`db46fdf43`), M3 unfolding transclusion & 3-mode chat (`3cf677235`), G2b server reprompt (`c3b1db8f7`, RED), Takes Apple 1.2 Report/Block (`7af87cc90`, `bb579581b`), 1.3 Magazine (`9967fc13f` + `3d252900b` + `e06f19758`, live HTTP 200 1.60s), Wave 6A G3 server multi-agent chat routes `/api/chat/*` + `SubmitPromptBar` (`be2379aae`, RED, deployed), and Wave 6B `choir.news` Exact Web WIMP W0 (`7c522c545`, deployed) with zero non-voice native growth (30 files / 2,760 lines / 12 names). Next: owner morning QA + TestFlight 1.2 archive (integrating K21 O1-O4 Free Tier & Onboarding), G3 mobile/web chat client loop, and 1.3 hybrid-encrypted Matrix chat (G4). UPDATE 2026-12-23: Exact Web Autopaper is a multi-column broadsheet by window width with uncropped photos, window title Autopaper and phone-only tap-to-read (4359ebc64), deployed to /exact/ and checked in a browser at 1440x900. The phone cases are not run on a simulator.'
  - id: K19
    path: docs/definitions/choir-textures-exact-yaegi-rlm-2026-12-20.md
    readiness: executable
    status: working
    depends_on: []
    note: 'ACTIVE PARALLEL OVERNIGHT TRACK (owner principles, 2026-12-20): Textures ARE Exact and the Go RLM / Yaegi doubled down. T0 (`71da8a1c2`), T1 (`96996d703`), T2 (`50c9da6a1`), T3 (`051ba0b5b`, RED), T4 (`ddb5f04ed`), M2 Wikidata/Commons entity visuals + Research REPL `24.0.0` + `BlockFigure` (`9b96ec274`), T5 recursive `beat.spawn` RLM & live `choir.texture_doc.v2` beat index (`79da54363` + `4904d0323`, RED, `deskprotocol` `25.0.0`), SQLite `readDB` + O(1) `rlm_inbox_cursor` (`da886f7dd`), Paper OOM/intake rescue (`b98274107`, RED), WAL read-pool actor log (`868fc6020`), P0 live paper health gate (`d5516f593`), zero-rescan emergent beats + `readConns=12` (`015cc0a6c`), and indexed trajectory run lookups + write-gen story-index cache (`b427430de`, deploying) are ALL LANDED. Note: premature Capture Desk flip (`cb4a68cc4`) was safely rolled back to live intake in `b98274107` while we consolidate onto ONE optimal router (`event_layer.go` + `capture_router.go` + `webxtract html2+`). Next: finish Slices 1b–5, wire deterministic `ProduceBeatIndexAt` + v2 story Textures, and Yaegi-Exact `TextureCheck`. UPDATE 2026-12-23: three-state expanding Rothko transclusion fields replace the SideNote/CiteCard rectangles (34e126389), deployed to /exact/. Under K23, Texture source sets moved to the v2 marker (8f43d45c0, 09668398b, 14d829f50).'
  - id: K20
    path: docs/definitions/choir-autocapital-compute-source-credits-2026-12-20.md
    readiness: executable
    status: parked
    depends_on: []
    note: 'Parked by the owner on 2026-12-22. Compute credits are on hold. Existing shadow metering remains in place.'
  - id: K21
    path: docs/definitions/choir-free-tier-and-onboarding-2026-12-21.md
    readiness: executable
    status: working
    depends_on: []
    note: 'DEDICATED MISSION (owner, 2026-12-21; pulled into Autoradio 1 v1.2 on 2026-12-22): Free Tier & Onboarding. ALL FOUR stations (O1-O4) LANDED on `origin/main` (17860f959): O1 free-tier no-cloud-VM host admission split (`c0d4f149a`, RED, deployed & live 401 verified), O2 device-aware on-device model selection & storage-safe setup (`889b502c5`, deployed), O3 signed-out local voice turns & public-paper retrieval (`17860f959`, RED, 162 SwiftPM tests + real iPhone app compile ok, native boundary unchanged at 30/2,760/12), and O4 programmatic Exact Texture onboarding survey & signed-out/free-tier state carry (`f9cc43e6c`, deployed). Ready to ship integrated in Autoradio 1 v1.2 after staging zero-VM sign-up drill + slim-simulator cold onboarding QA tour.'
  - id: K17
    path: docs/definitions/choir-kobo-thin-client-and-autoradio-2026-12-20.md
    readiness: executable
    status: parked
    depends_on: []
    note: 'Parked by the owner on 2026-12-22. Kobo works well enough. Further reader polish and speech work can wait.'
  - id: K22
    path: docs/definitions/choir-test-efficacy-and-speed-2026-12-22.md
    readiness: executable
    status: working
    depends_on: []
    note: 'DEDICATED MISSION (owner, 2026-12-22): 10-100x test efficacy and speed redesign (`TE0`-`TE3`, `docs/design/test-efficacy-and-speed-redesign-2026-12-22.md`). Baseline at `3430aa4a7`: 759,316 test LOC (668,612 Go test LOC vs 686,359 Go prod LOC; only 0.81% `t.Parallel()`; 535 `time.Sleep` waits; 18m26s Go CI wall clock / 143m28s runner time) while 6 live production escapes slipped past isolated unit tests. Three slices: TE1 six executable production invariants + historical escape counterexample harness (+1.5-3k LOC), TE2 template-DB cloning + virtual clocks + global-state removal + `t.Parallel()` (-10-25k LOC, >=30% faster CI), TE3 kill-preserving consolidation & brittle source-text deletion (-60-120k LOC). UPDATE 2026-12-22 14:15Z: TE1 (`bd0c32193`; 17/17 invariants enforced, 9/9 historical escapes verified fail then pass) is LANDED and LIVE on origin/main. Landing on Train 1, not yet on origin/main: TE2a (`EnableFullDuplex` and the fuzz deadline guard, `e67d355b4`) and TE2b (`test-host-module-eval.py` to `gate_tag nix` and the `test-podcast-worker-eval.py` P8 fix, `4d98d0f51`). The rest of TE2 and TE3 are not started. UPDATE 17:09Z: TE2a (`e67d355b4`) and TE2b (`4d98d0f51`) landed; `scripts/land` took 56s (`bcca62ac9`) and 48s (`d0ae2c171`) against 1,568s before.'
  - id: K23
    path: docs/definitions/choir-delivery-and-paper-substrate-2026-12-22.md
    readiness: executable
    status: working
    depends_on: []
    note: 'K23 and K27 share a lead. UPDATE 2026-12-30: K23-B2 large-doc source_ref retirement (25191d014ce9) and K23-Z1 transparent inline zstd og_bodies reader + logical witness decode + 9-kind SQL audit (a9ad7afb6c) are LANDED and LIVE on Paper (LIVE PAPER HEALTH: OK, disk down 83.6% -> 81.2%). K23-Z2 (transparent zstd writes + bounded 10%-duty online compactor + incremental_vacuum + compressed snapshot secret redaction, 86.4% local SQLite reduction) is 2x Tier-2 approved and running CI on lane/k23-z2-zstd-write-compact for ~20+ GB live Paper shrink; orphan source_entity retirement follows. Restore parity remains tracked.'
  - id: K24
    path: docs/definitions/choir-exact-textures-cutover-and-markdown-deprecation-2026-12-22.md
    readiness: drafted
    status: parked
    depends_on: [K19]
    note: '2026-12-27. Exact-only authoring and Markdown retirement parked. Keep typed reads, portable programs and v4 acceptance work independent.'
  - id: K25
    path: docs/definitions/choir-vision-voice-and-discourse-2026-12-25.md
    readiness: executable
    status: working
    depends_on: []
    note: 'NEW ACTIVE PARALLEL TRACK (owner, 2026-12-25): vision for research/texture RLMs (VIS-1 choir.ViewImage in RED, VIS-2 image_fit forecasts, uncropped/overlapping/multi-picture rendering), podcast density toward 50% of Autoradio airtime with rotating voices (V-Host-1b clipping, dead-clip pruning, feed/transcription scale), every podcast/take as discourse Textures (PD-0..PD-3), and four-stroke adaptive prioritization of images and podcasts. Work plan: docs/design/choir-work-plan-2026-12-25.md.'
start:
  captured_at: 2026-12-25T11:45Z
  source:
    canonical_ref: origin/main b06439201
    deploy_identity: 'staging and Paper VM 32fe2e29a803 (scripts/check-live-paper-health OK at 11:19Z, then BROKEN again during StartTelemetryRetirement with RSS 5.21-5.39 GiB; lane/texture-retire-streaming fix is in RED/CI, all other pushes frozen)'
  what_is_true_now:
  - 'origin/main b06439201 carries `paper-train-3` throughput cuts (2.51x lower total alloc_space, 1.74x lower live heap, 16.9x lower emergent-beat allocations on the Paper profile), the landing Exact embed + Autoradio section, `exact-mobile-train-1` (Wave R1 bundle/perf + many-windows runner-poison fix, Wave R2 session-boot dedup, Android FGS stopgap, problem doc), and the fresh current-architecture rewrite (32fe2e29a).'
  - 'P0 Live Paper Health Gate: 11:19Z OK after deploy 51771405638; at 11:29-11:37Z BROKEN again (RSS 5.21-5.39 GiB, MemAvailable 1.49-1.96 GiB, 0 OOM kills) because `textureSourceSetRetirePlan` still pins 2.44-3.03 GiB (66% of live heap) during `StartTelemetryRetirement`. `lane/texture-retire-streaming` (`90b9c5e94`, both RED seats ACCEPT, CI 51778088596 running) is the permanent streaming fix and is next to land.'
  - 'Exact Textures: V4-0 v4 spec landed (1ce63e5ec); V4-1 code in Round-2 RED; V-Host-2b vector readers and choir-desk-live-health held for P0; PD-0 baseline lane (3bbe34eeb) says 6,561 podcast episodes, 5,580 transcripts (99.7% of 7d), 1,874 clips, 0 podcast discourse objects/articles, 36 public clips, 3/3 Bloomberg News Now clips dead 404.'
  - 'Vision: provider/gateway and model catalog support image blocks by default, but no research/texture RLM turn has received pixels; `lane/rlm-image-input` (a88a3fd4b) adds `choir.ViewImage` and deskprotocol 27.0.0 in two-seat RED. No-crop/multi-picture lanes are in flight across Exact, web and iOS artwork.'
  - '2026-12-27. Use pinned Exact 2 across platforms. Exact 3 preview parked. Portable Texture programs and APIs govern.'
  - 'Autoradio 1.1 remains the last confirmed public release. On December 28 App Store Connect reported WAITING_FOR_REVIEW for 1.2 build 520275 from f2b4c22773fb. Check review and storefront independently.'
  - 'Live missions: K9, K14–K16, K18, K19, K21–K23 and K25. K13 and K24 are parked. Kobo and compute credits are parked.'
  worktrees:
  - path: .lane/trees/docs-work-plan-2026-12-25
    status: dirty
    class: goal_candidate
    owner: lead of 2026-12-25 docs sync
    touch: goal_owned
    recovery: lane rm docs-work-plan-2026-12-25 after landing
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
- on: 2026-12-29
  decision: Use DeepSeek for every K26 review
  said: 'dont use claude but do review everything with deepseek. claude being unavailable is no reason to keep work off of main'
  read_as: Use DeepSeek for K26 reviews.
- on: 2026-12-29
  decision: One independent DeepSeek reviewer per K26 change
  said: 'stop doubling up the deepseek reviewers. one review is fine. the point is to stay focused on the big picture: cutover to exact3 keeping the aesthetic constant'
  read_as: One non-author DeepSeek review suffices for K26, including red changes.
- on: 2026-12-28
  decision: Resume clean Exact 3 at iOS 1.2 submission readiness
  said: 'if its ready to publish you can resume exact 3 now'
  read_as: M5 takes priority until the signed build, release checks and listing are ready for submission. Continue submission, approval tracking and public smoke checks alongside clean Exact 3. Retire the adapter. Per the December 28 owner update, publish every verified clean build to /exact3/ and retain the existing root and Exact 2 routes.
- on: 2026-12-27
  decision: M3.5 replaces Svelte and Exact 2 Web before M4 polish
  said: 'shipping exact 3 to choir.news should be m3.5. We will polish it while it’s on choir.news.'
  read_as: 'One public client immediately after parity. The staged adapter remains parked.'
- on: 2026-12-27
  decision: K26 is the primary active campaign mission
  said: 'Great. Make this a throughline mission and make it the active mission in campaign'
  read_as: 'Start K26 before expanding product scope. Preserve K9 and the Paper P0 interrupt. K13 and K24 remain parked.'
- on: 2026-12-27
  decision: Keep Exact 2 and decouple Texture programs from any client
  said: 'The owner parked Exact 3, prioritized dynamism and asked to document the decision.'
  read_as: 'Supersedes the December 25 migration and Exact-only K24 target. Resume fixes, learning, user and voice publishing and Choir-in-Choir. See docs/big-picture.md#programmable-textures-and-the-client.'
- on: 2026-12-25
  decision: Exact 3 pivot, Exact Web/iOS cutover, and Android Play on Exact 2 first
  said: 'Exact 3 is a separate rewrite, not a normal bump; Exact 2 is a dead end for Web/iOS, so stop polishing it there and roll a change. Web first, then iOS; Android ships on Exact 2 first to the Play Store, then migrates to Exact 3 later.'
  read_as: 'Stop Exact 2 polish for Web/iOS; audit the Exact 3 rewrite and cut over Web then iOS (Phase 0 Design A/B spike on iOS); maintain exact2-release for Android Play (pin 69f7664971, FGS/nav stopgaps, arm64+armv7 AAB) and migrate Android to Exact 3 afterward. Play Console/$25 remains owner-side.'
- on: 2026-12-25
  decision: Vision for research/texture RLMs, podcast density toward 50% airtime, rotating voices, and adaptive four-stroke predictions
  said: 'our models dont have vision yet!!! we did everything thus far with blind models. ... we need more podcast density. more podcast frequency. more voice content. more voices. never was it meant to be a single voice. even the ai dj voice should rotate. ... aim for 50% of radio time to be podcast time ... textures write articles on every podcast ... treating them as a discourse, connecting them on shared content and interlinking their topics with world events. ... how do we integrate the learning engine in this? we should be predicting what images to include, what podcasts to listen to and analyze, adaptively.'
  read_as: 'Add K25 (vision, voice density and adaptive discourse): enable image input for research/texture desks (choir.ViewImage, image_fit forecasts), unify podcast/take/spoken-answer pipelines and scale feeds/transcription/clipping toward 50% airtime with multi-voice DJ rotation, produce discourse Textures for every podcast/take, and use four-stroke forecasts/settlements to choose images and prioritize podcasts adaptively. Work plan: docs/design/choir-work-plan-2026-12-25.md.'
- on: 2026-12-25
  decision: Editorial pictures uncropped, overlapping, multiple, and shown with related stories
  said: 'images extend above, overlapping with the text and metadata above them. currently we are cropping pictures oddly. also, do we ever get multiple pictures per texture? and we should display pictures with related stories if they have pictures ... similar for autoradio. cant crop the photo.'
  read_as: 'Remove fixed cover crops for story/editorial photos in web/Exact/Autoradio and iOS PiP/Lock Screen artwork; allow upward overlap with title/metadata; support multiple pictures per Texture and related-story thumbnails.'
- on: 2026-12-25
  decision: Symbolic program state with embedded content; double down on Exact, keep the semantic core portable
  said: 'it occurs to me important that the system be symbolically code. the state is a computer program. and you embed the content inside of it. rather than having a chat type that has code embedded inside it. or in other words, the message list of a single agent isnt the user experience model ... openai''s version locks in a chat interface model, while chat is the thing to transcend.'
  read_as: 'Durable state is a typed symbolic program/Texture with content embedded; chat and voice are inputs; keep domain logic in shared portable contracts while doubling down on Exact.'
- on: 2026-12-25
  decision: Document the work plan, update the campaign, and list out-of-date docs
  said: 'ok, lets make sure we document our work plan. and we should update the campaign shouldnt we. what other docs are out of date?'
  read_as: 'Author docs/design/choir-work-plan-2026-12-25.md, K25 goal file and claim, refresh campaign now/start/station notes, and list out-of-date docs with owners in the work plan.'
- on: 2026-12-22
  decision: Add K24 to extend Exact Textures to every desk and retire Markdown authoring
  said: >-
      One more mission to the end of this: deprecating markdown based textures so they're all exact; from pure text notes to the most complex interactive ensembles of content. Rlms will of course need updated/optimized prompts and repls to make this smooth and token efficient. Choir desk is our staging ground before we cutover all texture desks, and give exact texture tools to the rest of the rlms — the cutover when it hits the paper becomes part of the throughput and learning codesign
- on: 2026-12-22
  decision: Resolve D3 by parking Kobo and compute credits while keeping desk learning active
  said: 'Relayed owner decision. Kobo works well enough. Design desk learning and Paper throughput together and bring Exact Web, Choir Desk and live telemetry forward.'
  read_as: 'K17 and K20 are parked. K14 remains Autoradio desk learning. K9 measures what the four Paper desks learn against useful publication throughput.'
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
  slice: 'K26'
  source_ref: origin/main 1bd034a614
  deploy_identity: staging 2faa2cfcbd79, Paper 382dca68378d, health OK on December 28
  candidate: {id: none, state: none, ref: none, base: none, digest: none, scope: []}
  conjecture:
    id: K26-C42
    calibration_claim: 20261227T1701Z-exact3-moto-carrier-journey
    claim: One shared Exact carrier fetches, edits offline, refreshes to a corrected revision, rejects a truncated frame and restores after restart on both phones.
    test: One build per phone with shared contract and shared compiled X3WD frames over HTTP; compare logs, hierarchy and captures across the six-step journey.
    edge: missing_oracle
    delta_o: iPhone PIDs 15195/15210 and Moto PIDs 21765/22414 followed 360/270 to offline 840, B 630, reject rc -4 kept 630, 720, offline restore 720, then 810; Moto used real swipes/taps, iPhone programmatic shared controls.
    scope_if_supported: Shared contract, local module provider with diagnostic slider-label diffs, local HTTP fixture; no Choir account. iPhone finger touch, fresh container and screen readers open.
    status: supported
    evidence_refs: [docs/evidence/exact3-port-texture.md]
  decision:
    what: Learn through Texture experiments. Preserve workflows and improve layouts. After M3 ship clean Exact 3 as the sole client at choir.news in M3.5. Polish there before Android release. Apple released iOS 1.2 build 520275 on December 28. Storefront checks passed in the US, UK and Canada. Clean Exact 3 is active.
    kind: operational
    status: settled
    evidence_ref: docs/big-picture.md#programmable-textures-and-the-client
    owner_ratification_ref: owner direction 2026-12-27
  belief:
    believed_state: Two separate disposable fixtures showed shared Exact can carry an editable article mock across Web/iPhone/Moto (with fixture boundary checks) and preserve an inbox draft, input focus/caret and real-tone playback across incoming layout changes v1→v2→v3 and an interrupted pending layout request on all three targets. Port Carrier remains a disposable spike, never Autoradio 1 or a Texture model; fixture mocks are not product design.
    main_uncertainty: Remaining M2 capabilities (playback-driven visuals with manual override, cancellation/account isolation, lock-screen playback) and actual product design from canonical Texture and the revised Autoradio spec are separate, unproved by these fixtures.
    next_observation: Compare the running product journey and its missing capabilities against the matched-device matrix. The disposable Studio and inbox probes are finished. Do not expand them.
  blocker_or_risk: Diagnostic providers and labels depend on unpinned diffs; iPhone finger touch/fresh-container permission, VoiceOver/TalkBack traversal, real Choir backend/auth, canonical Texture semantics, account isolation/cancellation, lock-screen playback and release packaging remain open. Studio/inbox mocks are not product design.
  next_action: Keep K26 active through the full Autoradio 1 release inventory. Keep the desktop Paper pixel check from preview f8a653298f. Finish desktop restoration, signed-in Chat and the missing applications in clean Exact 3. Replace Exact 2 handoffs with working destinations. Verify each on Web and both phones where applicable. Publish verified previews and continue to the next open workflow. Verify iOS production installation and playback separately.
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

## Autocapital across the campaign

Owner direction, 2026-12-29. **Autocapital is fourth in product order and
already a design responsibility of every mission.** Follow the
[doctrine](../choir-doctrine.md#exact-texture-and-autocapital) and
[four strokes](../learning-engine.md#autocapital). Before adding a recurring
computation, say what understanding it should improve, who predicts that
impact, what it displaces and how the next investment will learn from it.

K9 carries the protocol. K23 preserves the history economically. K27 tests
whether different organizations of RLMs learn more from that history.
K26 makes the same exact revisions inspectable and reusable. Autoradio
performs them over time. K20 retains its separate credit and attribution
sequence. No station advances on the strength of this direction alone.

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
  Kobo and the old K13 migration are parked. K26 owns the active clean Exact 3 cutover.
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
- **Level 4, Autocapital product rollout (parked).** K20: shadow metering of compute cost and source
  attribution (K9 and Law L9 supply the attribution), then the contributor
  thin-client voice pool and a double-entry ledger behind the voice-is-biometric
  wall, then the source-provider portal. Payouts wait for an owner ruling and
  counsel.

K16 (Image Corpus and the Distribution Desk) serves Levels 2 and 4 through the
Seam 2 and Seam 3 contracts below; it is the media-team engine for the marketing
launch.

## Active

**Primary — [K26, clean Exact 3 decision and mobile releases](choir-exact-mobile-and-release-2026-12-27.md).**
Apple released [iOS 1.2 build 520275](../changes/2026-12-28-app-store-listing-for-ios-1-2.md) on December 28. Clean Exact 3 is active now. Build the replacement in `mobile/Autoradio3` and verify the [release inventory](../design/autoradio-1.md#release-inventory) against Exact 2. Edit the [Autoradio 1 working spec](../design/autoradio-1.md) before rewriting screens. M3.5 replaces both legacy Web clients at the root before live polish. Keep incident response ahead of feature work.
**K26 remains open after every preview release.** Track the [desktop window and app acceptance checks](choir-exact-mobile-and-release-2026-12-27.md#replacement-work-still-open) alongside the full inventory. Preview `60eda84ab5` passed windowed Settings and inactive scrolling in both Web engines. The [shared correction replay](../evidence/k26-front-replay-2026-12-29.md) caught a bare article open. Preview 050814803b passed the correction replay and a real public open in both Web engines. See the [Web performance baseline](../evidence/k26-ui-perf-2026-12-29.md). Check independent document history and selection next. Account recovery, package management, recording, computer controls and public Choir Desk have fixture coverage. Server rollout and authenticated acceptance remain separate. Earlier preview `621a5aca77` restored desktop Paper with zero changed pixels. A public drag moved row two to five. The Distrobox story expanded its first citation in place. Desktop windows, Shows, account access and Ask shipped in this preview with intercepted private checks. Computer isolation, document history and Mail threads have fixture checks. Live signed-in checks remain open. Complete them alongside Textures, Mail, Files, Notebook, Imports and Settings. The owner directed K26 to use one DeepSeek reviewer per change on December 29. A launcher link to Exact 2 leaves that workflow open. Resume the next missing workflow after each verified release. The iOS 1.2 release closed M5 alone.

The previous migration remains parked. Other stations retain their evidence
and yield release priority to K26.

**Parallel — [K27, the persistent newsroom](choir-persistent-newsroom-2026-12-27.md).**
The [desk network](choir-persistent-newsroom-2026-12-27.md#the-desk-network-and-the-beat-graph)
learns how to distribute work. Every layer is a desk responsibility.
Beats are vertical subjects spanning layers. Scale concurrent work within
a responsibility independently of subdividing a subject. Desks keep trajectories,
subscribe through predictions and learn when to deliberate. Compare editorial
quality and total inference on the same arrivals. Couple K9 research with
[K23 storage](choir-delivery-and-paper-substrate-2026-12-22.md) through
one reader inventory, replay proof and recovery boundary. K27 owns editorial
outcomes. K23 owns physical storage changes. Start K23 SR/S0 and K27 N0 together.
K27 N0 and K26 share a two-revision development example now. Trace actual
reader order and historical article targets before changing ranking.
K27 N1–N7 test precommitted forecasts at Capture, story, beat and front.
N8–N9 verify shared and private editions with K26. N10 requires K23 S1. K26 remains primary
and owns clients, routing and releases. Coordinate API changes and deploys
with its lead. Owner direction on December 29 assigns K23 and K27 to one
lead with Astra medium and Neon high implementing, Gemini Helium and
DeepSeek reviewing. Use both independent seats for protected changes.

**K27 editorial objective (owner, December 29).** Give the most consequential
developments the best placement and sustain a deeply sourced account as
each major story unfolds. Judge the [story and edition together](choir-persistent-newsroom-2026-12-27.md#editorial-depth-and-order).
Raw articles are input to editorial desks. Editors covering a beat, the global
front, a reader's edition and Autoradio write their own accounts and
select what they transclude. Only that editorial act places material
before readers or listeners. Preserve the underlying articles. Measure
the understanding conveyed and the attention consumed.

Seed research topics from the Paper categories. Learn sub-beats from
[observed research throughput and source evidence](choir-persistent-newsroom-2026-12-27.md#learning-the-topic-graph-from-work).
Editors covering sub-beats report to the parent editor, who composes the report for the front.

Start at routing. Capture supplies research. Each research desk retrieves
earlier Textures and builds on them through revision or pinned transclusion
before the editor synthesizes across accounts.
A missed connection can split one developing account across front slots.
Trace the [three Linux 7.5 stories](../problems/autopaper-linux-75-triplicate-2026-12-27.md)
from capture through publication. Record which candidates vector search,
BM25 and graph lookups actually supplied, which reached the desk and why
each new document opened. Replay the same evidence after 243 intervening
publications and with concurrent arrivals. Require one continuing reader-facing
account of the same patch and finding. Preserve all three inputs. Keep the
unrelated headset patch and genuinely distinct angles separate. Measure
repeated reader-facing coverage and false merges on a wider sample. Verify the
result on the front page and in Autoradio. Review existing duplicates for
reversible consolidation that preserves old links and revision history.

Work that is being done and has a real next step, coordinated under the
**December 2026 → February 2027 horizon** in [big-picture.md](../big-picture.md)
and [Universal Texture as Agent Context & Yaegi–Exact Bridge](../design/universal-texture-agent-context-and-exact-bridge-2026-12-21.md).

- **K23 (Level 0), Delivery and Paper substrate:**
  [goal file](choir-delivery-and-paper-substrate-2026-12-22.md). Routing is
  restored, the rollback baseline follows completed walks and `d@e` refreshes
  unaided. Disk read 86.5% on December 23; measure the store and bring it
  below 85%, then reduce the hot database toward 20 GiB, with 10 GiB as a
  stretch goal.
- **K9 (Level 0), World-Machine Learning Engine & One-System Consolidation:**
  [World-machine learning engine](choir-world-machine-learning-engine-2026-12-16.md).
  WM0/WM1/WM4/WM9 proved; 7-day lane-CI clock on d@e scores Dec 24. WM10's
  single Capture Router is live (`bcca62ac9`, boot fix `d0ae2c171`). Capture, Research,
  Texture and Management must learn together to deliver 10–16× more useful
  stories per hour. Count independent stories and material updates only.
  Duplicate prevention (`df56acf26`), version-churn control (`23c71437b`) and
  empirical Research-gap odds (`9ce406f95`) are deployed; their effect on
  throughput is not yet measured.
- **K25 (Level 1/2), Vision, voice density and adaptive discourse:** [K25 goal file](choir-vision-voice-and-discourse-2026-12-25.md).
  **New active track (owner, 2026-12-25):** VIS-1 `choir.ViewImage` + image
  input for research/texture RLMs (two-seat RED), uncropped/overlapping
  multi-picture rendering lanes, Phase 1 natural multi-voice DJ rotation
  (`58f3c9af5`, ORANGE), podcast density toward 50% of Autoradio airtime
  (V-Host-1b semantic clipping, dead-clip pruning, feed/transcription priority
  scale), podcast/take discourse Textures (PD-0 `3bbe34eeb`, PD-1..3), and
  four-stroke `image_fit`/`discourse_priority` forecast-settlement. Work plan:
  [choir-work-plan-2026-12-25.md](../design/choir-work-plan-2026-12-25.md).
- **K16 (Level 2/4), Imagery and Automated Media Team:** [Image Corpus and Automated Media Team](choir-imagery-automated-media-team-2026-12-19.md).
  **Partly live (2026-12-22):** 4 to 5 of 30 front stories serve a real File
  photo from Wikimedia Commons (`78d8d7bd1`, `03bb7ec31`), none AI-generated.
  Coverage and picture choice are still weak; K25 vision and no-crop picture
  work now address choice/quality. Distribution drafts remain gated
  behind owner approval and `DISTRIBUTION_*` credentials (January dogfood track).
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
- **K22, Test efficacy and speed:** [Test efficacy and speed](choir-test-efficacy-and-speed-2026-12-22.md).
  TE1 (`bd0c32193`), TE2a (`e67d355b4`) and TE2b (`4d98d0f51`) are landed; the
  rest of TE2 and TE3 are not started.
- **K19 (Level 1), Autopaper and Texture:** [Textures are Exact and the Yaegi RLM](choir-textures-exact-yaegi-rlm-2026-12-20.md).
  T0–T5 (`71da8a1c2`..`4904d0323`, `deskprotocol` `25.0.0`), M2 Research REPL
  `24.0.0` (`9b96ec274`), SQLite `readDB` + O(1) `rlm_inbox_cursor`
  (`da886f7dd`), WAL actor-log read pool (`868fc6020`), zero-rescan emergent
  beats (`015cc0a6c`), and Slice 1a indexed trajectory runs + write-gen
  story-index cache (`b427430de`, deploying) are all landed. Next: finish
  Slices 1b–5, wire deterministic `ProduceBeatIndexAt` + v2 story Textures, and
  Yaegi–Exact `TextureCheck`.
- **K24, parked** — [historical cutover](choir-exact-textures-cutover-and-markdown-deprecation-2026-12-22.md).
  Preserve text, typed projections and replay. Verify v4 independently.
- **K21 (Level 3), Free Tier & Onboarding:** [Free Tier and Onboarding](choir-free-tier-and-onboarding-2026-12-21.md).
  All four stations (O1 no-VM free-tier host split `c0d4f149a`, O2 device-aware
  model selection `889b502c5`, O3 signed-out local voice turns `17860f959`, O4
  Exact Texture onboarding survey + state carry `f9cc43e6c`) are landed on
  `origin/main`. Next: staging zero-VM drill + slim-simulator cold onboarding
  QA tour.
- **K14 (Level 1):** [Autoradio four-stroke desk and listener learning](choir-autoradio-desk-learning-2026-12-19.md).
  Mirror of `desk:autoradio` events into the listener's K9 hypergraph landed
  (`0f9616f8e`); the desk promotion and listener learning stations are pending.
- **K13, migration parked** — [historical plan](choir-exact3-simplex-local-autoradio-2026-12-19.md).
  The continuous Metal Simplex landed. Local voice and onboarding remain useful on Exact 2.
- **K15 (Level 0):** [sparse adaptive beats and Choir/OSS reporting](choir-sparse-beats-sandbox-reporting-2026-12-19.md).
  The sparse beat lifecycle, the `github_repo` provider and the `oss-reporter`
  desk landed; live beats in d@e are still 0 (see K9).

## Incomplete or unproved live

Landed in code is not live. These need an explicit unblock before they are
called working, and no one should build on them as if they ran.

- **K16, Visible Real Story Images & Distribution Desk.** [The goal file](choir-imagery-automated-media-team-2026-12-19.md).
  *Read 2026-12-22 17:10Z on live `choir.news`:* **4 of 30 front stories show
  an image**, all Commons File photos; automatic AI story images stay off
  (`16266fe7d`). *Also gated:* `199` `distribution_drafts` remain in
  `pending_approval` with `0` published until the owner issues an approval act
  and provides `DISTRIBUTION_*` credentials (January dogfood track).
- **K9, WM2/WM3/WM5-WM8 live gaps.** [The goal file](choir-world-machine-learning-engine-2026-12-16.md);
  landed and drilled on d@e with defects recorded in its ledger. The paper VM
  management-queue root cause landed in K19 `T0` (`71da8a1c2`, proved live on
  Node B paper VM), but d@e still has unproved live beats, prominence events in
  `scores.json`, and settled carry chains, plus stale self-dev ops and My
  notebook edit 409. The 7-day lane-CI Brier clock runs to 2026-12-24T04:02:10Z.

## Parked by the owner on 2026-12-22

The Kobo works well enough for now. Further polish and compute-credit work
can wait. The existing mission numbers below identify the work on hold.

- **K17 (Level 1/2), Kobo thin client:** [Kobo thin-client and two-way Autoradio](choir-kobo-thin-client-and-autoradio-2026-12-20.md).
  S0 (`67ce8fae5`), S2 (`/api/autoradio/thin/*` + `internal/speechcache`,
  `7ee91f68d`), and HTML story attrs (`cf7c9835d`) are live on staging. Kobo
  N365 runs `kobo-choir` Newspaper Mode V1 with inline links, persistent 5-slot
  bottom bar (`Prev|Stories|Related|Radio|Next`), horizontal swipe paging/back
  gestures, custom `kobod`, and auto-update off (`yusefmosiah/oboe` `2485bd374`).
  Deferred work includes on-device server speech playback, `/thin/queue` paging +
  ETag/304, and V0 clip relocation.
- **K20 (Level 4), Autocapital:** [compute credits matched to the sources Autopaper cites](choir-autocapital-compute-source-credits-2026-12-20.md).
  **C1** (shadow metering + pure source attribution + report CLI) landed at
  `18bfa7b36` and is live on Node B (`87/87` exact-match rows against
  `go-choir-gateway`, zero errors, zero payouts). Deferred work includes a trailing-epoch report
  for owner top-20 reading; C2/C3 wait behind C1 numbers + counsel.

## Next

### Management closes the learning loop across desks

**Next consequential work once the current workstreams yield** (owner,
2026-12-26). Keep current delivery and the P0 gate first. This is queued
under K9, with no new parallel workstream.

Management turns the learning engine’s accumulated evidence into intentional
changes to the computer. The test is whether it notices a standing owner
intention going unmet across desks and initiates a useful correction without
the owner having to spot the problem or prescribe the fix.

Start by tracing one real miss from the owner’s intent through commitments,
outcomes and subsequent actions. Find where the loop stops. Distinguish
system writes under Management’s authority from decisions Management actually
made. Routine capture routing stays with the Capture Router.

Use the owner’s target of 50% of Autoradio play time in podcast clips as a
worked example. Establish actual listening seconds over a stated window.
Story coverage and scheduled minutes alone cannot answer that question.
If playback evidence is missing, record that gap first. Compare what the
desks knew about supply, matching, selection and playback before choosing
an intervention.

Management should commission investigation, precommit the predicted effect
and admit Engineering through the existing capsule boundary when a change
is warranted. Independent evidence must settle whether the owner’s outcome
improved. A green build alone cannot settle it. Since the owner already
identified this example, prove autonomous discovery on a fresh miss.

This is an onramp to Choir-in-Choir. A development computer could take one
real assignment through its native desks and return evidence for independent
verification. Leave the deployment, thread and Texture design open until
the trace shows what is missing.

### Existing delivery sequence

- **Immediate (2026-12-25):**
  1. P0: land `lane/texture-retire-streaming` (`90b9c5e94`) when CI is green,
     prove `scripts/check-live-paper-health` exit 0 and capture post-recovery
     pprof; no other pushes until health passes.
  2. Land queued lanes one push at a time with deploy settle: Exact Web
     `exact-web-ci` then `/exact/` publish + live 6/16-window verify; Exact
     Textures host-only `vectors-host-readers` + `choir-desk-live-health`; then
     this work-plan/campaign docs lane.
  3. Promote completed reviews: V4-1 Round-2 Seat 2, VIS-1 two-seat RED,
     `PD-0`/PD-0b, DJ rotation ORANGE, Android AAB hardening; start V4-2
     Choir Desk conversion, PD-1 discourse ingestion, and exact2 combined AAB
     proof on Motorola + A13.
  4. Run the $0 Mac Metal podcast vector backfill (~97k passages) once mobile
     builds clear the Mac; prune dead 404 clips + ship V-Host-1b semantic
     clipping and raise programme clip caps toward 50% airtime.
- **Rest of December (morning QA + App Store 1.2–1.5 + Exact 2 Web):**
  Owner QA pass on 1.1 PiP/YouTube fixes, 1.2 unfolding transclusion/chat,
  1.3 Takes/Magazine, and K21 O2–O4 cold onboarding; TestFlight 1.2 archive;
  K18 G3 mobile chat client + G4 hybrid-encrypted Matrix VMs; independent v4 acceptance;
  K25 V1–V3 and four-stroke image/podcast prioritization; Exact 2 bug fixes; and K9 7-day lane-CI Brier scoring after
  `2026-12-24T04:02:10Z`.
- **Out-of-date docs:** the refreshed 2026-12-25 list with owners is in
  [choir-work-plan-2026-12-25.md](../design/choir-work-plan-2026-12-25.md)
  §8 (K9, K16, K18, Exact Web cutover table, system definition §7, MESM-TTS,
  EXACT reference, K13, system-map, K24).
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
ruling of 2026-12-19, [big-picture.md](../big-picture.md)). Android stays on Exact 2 alongside Web and iOS.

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
