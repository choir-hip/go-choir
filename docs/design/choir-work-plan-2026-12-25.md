# Choir work plan (2026-12-25)

Standing: governing | kind: decided | settled-by: owner direction of 2026-12-25 ("lets make sure we document our work plan. and we should update the campaign shouldnt we. what other docs are out of date?")

This is the working plan of the 2026-12-25 wave. The standing mission list is
[the campaign](../definitions/choir-campaign.md); the product frame is
[the system definition](choir-system-definition-2026-12-24.md); what exists
today is [current-architecture.md](../current-architecture.md). This page says
what we are doing now and in what order, so the threads and lanes share one
frame. It changes no behavior (green; rollback: revert).

## Direction (owner, 2026-12-25)

- **State is a symbolic program; content is embedded in it.** The durable
  artifact is a typed program/document with content blocks and actions —
  not a chat transcript with code attached. The message list of a single agent
  is never the user-experience model. Chat and voice are Level 2 input;
  Exact Textures are the state.
- **Double down on Exact, keep the semantic core portable.** Exact's
  Contract/retained-scene/reducer model fits the symbolic-program direction
  better than a chat-interface product. Keep domain logic in shared Exact
  TS/Go/texturedoc contracts; if Exact 3 stalls, swap hosts/renderers without
  forking business logic.
- **Exact 3 is the Web/iOS destination; Android ships on Exact 2 first and
  migrates later.** Exact 2 polish stopped for Web/iOS; Exact 2's
  `exact2-release` is maintained for Android Play until Android migrates.
- **Resource efficiency is a first-class goal.** We run on-device models and
  paint the UI; measure RSS, alloc space, bundle bytes and airtime, not only
  feature presence.
- **Vision is now on.** Models are image-capable by default; the gap was that
  no pixels reached the research/texture RLMs. Give the desks eyes, then let
  the four-stroke engine learn image choice from outcomes.
- **Voice density: aim for ~50% of Autoradio airtime to be podcast/voice
  content.** More podcast frequency, more feeds/transcripts/clips, more voices
  (never one voice; rotate the AI DJ naturally), plus Takes as Exact Textures.
- **No switches, no hidden dossiers, no model-call quotas.** User
  personalization lives only in the user's own readable/editable files.

## Workstreams and current status

### 1. Paper health and throughput (P0 first)
- **P0 gate:** `scripts/check-live-paper-health` must exit 0 before feature
  waves and after every deploy. On 2026-12-25 the Paper OOM'd twice; the
  retirement pass pins ~3.03 GiB (`textureSourceSetRetirePlan` raw body +
  decoded revisions).
- **Immediate fix:** `lane/texture-retire-streaming` (`3e87698f9` /
  `90b9c5e94`): bound retention ≤8 MiB, both RED seats ACCEPT, landing first
  when CI is green and the push slot opens; follow-up later for Seat 2's
  Medium snapshot-text finding (entity verification retains ~10–25 MiB in the
  48×256 KiB probe).
- **Landed throughput wins:** `paper-train-3` (`b21829d33`, deployed
  `32fe2e29a803`): total `alloc_space` 2.51× lower, live heap 1.74× lower,
  `detectEmergentBeatsIndexed` 16.9× lower, `ProminenceCheck` gone.
- **Next (Wave P3):** `IngestCapturesBatch` / `ApplyObjects` map copies (37.8%
  alloc; `Events` map 8.66 GB) and `encoding/json.literalStore` (42.5% live
  heap / 76% live objects). Keep measuring distinct useful stories/hour and
  never deploy past a broken Paper.
- **Target:** 3×–10× throughput; current measured 24 h 21.96/hr, 6 h
  35.83/hr, earlier burst 75/hr.

### 2. Exact 3 pivot and Exact Web / landing
- **Web:** Exact 3 Web is portable via `"modules": ["app-sources"]`
  (generated named exports replacing `answer(source, ...)`, storage shim,
  browser passkeys, root cutover; no `host.web.base`). Deliver Exact Web
  parity + Exact default on `choir.news` concurrently.
- **iOS:** Phase 0 spike (1–2 d) chooses Design A (stateless `app.ts` + native
  providers; 20–35 agent-days) vs Design B (shared TS bundle in
  `local/autoradio` via JSC; 10–18 d) vs a hybrid/native core when Exact 3
  offers production module/actor support; judge on memory/launch, one source
  of truth, on-device models, Textures and release risk. Android Exact 3
  later (8–15 d) after Play ships on Exact 2.
- **Landed / queued Exact 2 Web train:** `lane/exact-mobile-train-1`
  (`b06439201`) landed (Wave R1 bundle/perf + many-windows runner-poison fix,
  Wave R2 session-boot dedup, Android FGS stopgap, problem doc);
  `lane/exact-web-ci` (`ec82b5fbe`) queued behind P0; `/exact/` publish after.
  Many-windows crash root cause: `IterationLimit` from O(N²) `groundRoomed` in
  `members-ground.contract`, not a browser/OOM crash.
- **Landing embed:** signed-out `/` embeds one same-origin `/exact/` frame +
  Autoradio section (`b9a55e9b8`/`b21829d33`); live staging proof pending
  deploy.

### 3. Exact Textures v4 and Choir Desk
- **V4-0 spec** landed (`1ce63e5ec`): `choir.texture_doc.v4` =
  `chart`/`graph`/`scene` + pure `StateAt`, lock `4.0.0`; Choir Desk
  conversion to v4 is the evaluation for Exact Textures working.
- **V4-1 code** (`lane/texture-v4-core`, `b7de90130`): Go schema/eval/custody/
  publication + web renderer + Exact contracts/views; 3 RED blockers fixed;
  Round-2 Seat 1 PASS, awaiting Seat 2.
- **Next:** V4-2 Choir Desk conversion, V4-3 E2E acceptance proof; then V4
  writers for all desks and K24 markdown retirement. `V-Host-2b` vector
  readers (`831e68b82`) and `choir-desk-live-health` (`687b3c7f3`) are ready
  and waiting behind P0.

### 4. Vision for research and texture RLMs
- **Already present:** provider/gateway image blocks, image store/resolver,
  model catalog vision default; `toolloop.go` routes image-bearing turns off
  text-only `iceman-contributor-free` to vision-capable members.
- **Missing:** research/texture turns receive no pixels; tools return only
  metadata/IDs. `VIS-1` (`lane/rlm-image-input`, `a88a3fd4b`) adds
  `choir.ViewImage`, corpusd image view endpoint (non-AI rights-cleared, 1–6
  candidates), generalized image injection, `deskprotocol` `27.0.0`;
  in two-seat RED review.
- **Next:** `VIS-2` four-stroke `image_fit` forecasts settled against
  non-author outcomes (hero choice, visual verifier, engagement), per
  show/topic/entity.
- **Picture layout (owner):** never crop editorial photos; images extend
  above and overlap title/metadata; show pictures on related stories that
  have them; support multiple pictures per Texture/sequence. Lanes:
  `radio.contract`/`reader.contract`/web Texture; iOS PiP/Lock Screen
  contain; `texture-block-views.contract`/`texture-v2.css` after V4-1.

### 5. Podcast density, transcription, clipping and multi-voice
- **Baseline (2026-12-25):** 500 verified feeds; 6,561 episodes (3,226/7d),
  5,580 transcripts (85% all-time, 99.7% 7d), 1,874 clips across 936 stories;
  public clip API only 36 clips/21 stories (3/3 Bloomberg News Now clips are
  dead 404s); programme caps `programmeMaxClipsPerCand = 3` and prompt "one or
  two clips in all"; vectors for podcasts/takes 0/5,555 until backfill.
- **Supply:** automated feed discovery/verification to 2,000+ feeds; tiered
  polling (fast for breaking shows); priority transcription queue ranked by
  predicted value; measure time-to-transcript. Two workers (7+5 `tstt` jobs)
  near parity at 500 feeds; scale capacity as feeds grow.
- **Clipping/airtime:** V-Host-1b semantic clipping over all transcripts; Omny
  404 clip pruning + liveness evaluator; fix client clip playback
  (`clip_record_missing`, Web/Android `ClipLocator`); raise programme caps;
  measure `podcast_share_of_airtime` toward 50%.
- **Voices:** Phase 1 natural DJ rotation (`t3/autoradio-dj-voice-rotation`
  `58f3c9af5`; 10 mesm voices, compact cast on low-memory, Settings
  "Natural rotation" default) in ORANGE review; Phase 2 carry voice slot into
  iOS/Android native voices.
- **Discourse/Textures:** `PD-0` baseline `3bbe34eeb`; `PD-1` unified
  podcast/take/spoken-answer discourse objects + cross-podcast/world-event
  edges; `PD-2` every-podcast and take Discourse Textures (citations, clips,
  transclusion, multi-speaker, 2+ rights-checked pictures); `PD-3` world-event
  story integration. Takes use the same pipeline as Textures (`responds_to`,
  voice playback, citations).

### 6. Learning engine integration (four-stroke)
- Forecast before acting: `image_fit` (which images to include),
  `discourse_priority` (which podcasts/episodes/takes to transcribe, analyze,
  clip, air), clip `p_heard`/completion (existing K9 listener loop).
- Settle from world outcomes: airing/listen/skip/completion, clicks/dwell,
  citations and visual-verifier/management judgments; lessons update prompts,
  feed weights, queue priority, image priors; trust attaches to desks.
- Personalization only in the user's readable files; no hidden dossiers.
- Measure calibration (Brier) and the self-score vs external-score gap.

### 7. Android Play on Exact 2 (then migrate)
- **Strategy:** ship Android on Exact 2 first, migrate to Exact 3 later.
- **Built:** arm64 Motorola and armv7 Galaxy A13 lab builds; 32-bit spike
  built/installed/ran model-less armv7 APK in ~48 min (system TTS interim);
  `exact2-release` pin bump `69f7664971` with patches/armv7 fixes and dark
  nav/status chrome (`t3/exact2-android-release-chrome`, ORANGE PASS); Android
  FGS background-playback stopgap landed in `b06439201`.
- **Next:** combined `arm64-v8a` + `armeabi-v7a` signed production AAB pipeline
  (`t3/android-play-aab-release` hardening), Play Console setup/$25/signing/
  service account (owner-side), `assetlinks.json` Play App Signing cert for
  passkeys; prove Motorola dark nav + screen-off playback and A13 armv7 +
  combined AAB.
- **Native mesm Heart on 32-bit** remains a separate lane after the Play path.

### 8. Docs and campaign hygiene
- **Done today:** `docs/current-architecture.md` rewritten fresh (`32fe2e29a`);
  this work plan + K25 goal file + campaign refresh + EXACT reference/K13/
  big-picture/system-map corrections in the same docs lane.
- **Known out-of-date docs to refresh (owners):**
  - `docs/definitions/choir-campaign.md` (this change; `now` and station notes
    updated to 2026-12-25).
  - `docs/definitions/choir-world-machine-learning-engine-2026-12-16.md` (K9;
    old claims/settlements and throughput slice; Efficiency to refresh `now`
    with `paper-train-3` profile, claims `0704Z`/`0717Z`, P0, Wave P3, podcast
    prioritization).
  - `docs/definitions/choir-imagery-automated-media-team-2026-12-19.md` (K16;
    old "0 images live" and pre-vision notes; Exact Textures/Web to update
    visible image count, `choir.ViewImage`, multiple pictures, takes as
    Textures).
  - `docs/definitions/choir-autoradio-gzhel-chat-scripta-2026-12-20.md` (K18;
    pre-v1.2/v1.3 state and pre-podcast-density/rotation; Exact Web to refresh).
  - `docs/design/choir-news-exact-wimp-lens-2026-12-21.md` (cutover table:
    A1/B1/B2/D1 now landed/queued; C3 queued; update before next Exact Web
    wave; Exact Web).
  - `docs/design/choir-system-definition-2026-12-24.md` §7 (v4 now specified/
    V4-1 in review; `BlockTransclusion` live; add Vision/voice density
    pointer to this plan).
  - `docs/design/choir-desk-rlm-api-v0-2026-12-22.md` (v0 status/roadmap now
    superseded by the v4 spec `1ce63e5ec` and V4-1 code; Choir Desk owner).
  - `docs/design/podcast-discourse-object-graph-2026-12-25.md` (only in lane
    `podcast-discourse-baseline`; lands with PD-0).
  - `docs/reference/MESM-TTS.md` (add DJ rotation/multi-voice cast note).
  - `docs/reference/EXACT.md` / `docs/definitions/choir-exact3-simplex-local-autoradio-2026-12-19.md`
    (Android parked wording superseded; Exact 3 rewrite findings and pivot).
  - `docs/system-map.md` (2026-11-22 snapshot; add dated corrections and
    point to `current-architecture.md`).
  - `docs/definitions/choir-exact-textures-cutover-and-markdown-deprecation-2026-12-22.md`
    (K24 S1 now specified/slices staged; refresh `now` when V4-1 lands).

## Order and gates
1. **P0 recovery first:** land `texture-retire-streaming`, prove
   `check-live-paper-health` OK (exit 0) and post-recovery pprof; freeze other
   pushes while broken.
2. **Land queued lanes one at a time** (one push, wait for CI + deploy settle):
   Exact Web `exact-mobile-train-1` (already landed) → `exact-web-ci` →
   `/exact/` publish; then Exact Textures host-only `vectors-host-readers` and
   `choir-desk-live-health`; then `texture-retire-streaming` (or first if P0
   still broken); then P0-follow-up lane.
3. **Parallel lane work (no pushes while P0):** V4-1 Round-2 RED; `VIS-1`
   RED; `PD-0b`; DJ rotation ORANGE; Android AAB hardening; picture layout
   lanes; K25/V4/PD planning.
4. **After P0 and queued landings:** V4-1 → V4-2 Choir Desk → V4-3; `VIS-1`
   → `VIS-2`; PD-1 → PD-2 → PD-3; V-Host-1b semantic clipping + vector
   backfill; `exact2` combined AAB proof; Exact 3 Web parity then iOS Phase 0.
5. **Every behavior landing:** CI green, deploy, staging proof, change entry,
   health gate; every red change two non-author seats; docs gates for docs.

## How we judge progress
- Paper: live health OK; useful distinct stories/hour; RSS/alloc/heap; P0
  incidents.
- Exact/Textures: V4-2/3 acceptance proof; Choir Desk v4 live; bundle bytes;
  many-windows interaction; Exact Web parity.
- Vision: RLM runs that received image blocks and acted on them; image-fit
  forecast calibration; reader/listener outcomes; no-crop/multi-picture
  proofs.
- Podcasts/voice: aired podcast share; clip success/liveness; time-to-
  transcript; transcripts/clips per episode; articles/discourse links per
  podcast; distinct voices and consecutive-repeat rate; listen/skip completion.
- Learning: settled forecasts, Brier/calibration, self-vs-external gap,
  improved feed/queue/image choices after lessons.
- Android: signed combined AAB builds; Motorola/A13 proofs; Play upload ready
  (owner console pending).
