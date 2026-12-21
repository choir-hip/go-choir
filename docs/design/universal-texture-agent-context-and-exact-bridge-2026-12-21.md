# Universal Texture-as-Agent-Context, the Yaegi–Exact Bridge, and Code-First Media (2026-12-21)

Standing: undecided | kind: wanted | settled-by: owner approval of the compressed ontology, the first Yaegi-to-Exact `TextureCheck` prototype, and rights-permitted real-image rendering in Autopaper | note: new architectural compression capturing the owner's 2026-12-21 direction; separates existing facts on `origin/main` (`f22702d62`) from proposed design.

Class: green (design doc). Rollback: revert. Written 2026-12-21 from `origin/main` at `f22702d62`.

Read alongside [Choir Doctrine](../choir-doctrine.md), [Four-Stroke Learning Engine](../learning-engine.md), [Layout as Content: Texture-as-Layout and Visual Surfaces](texture-as-layout-and-visual-surface-2026-12-21.md), and [Textures ARE Exact and Yaegi RLM audit](textures-are-exact-and-yaegi-rlm-audit-2026-12-20.md).

---

## 1. Thesis: One Primitive — Texture as an Intelligent, Self-Curating Context

> "All RLMs should have texture tools; let texture be the versioned state for all persistent agents. It's where that agent keeps track of its own prompt, agenda, etc., which defines its context when called. Textures store objectives, predictions, results, verification, measurement, and impact estimations. Every agent regardless of capabilities has this. Basically, a texture is an addressable pattern of information. An intelligent self-curating context." — owner, 2026-12-21

Today, Choir splits agent state, editorial documents, layouts, and interactive apps across several overlapping abstractions: `desk`, `beat`, `subbeat`, `management_task`, `run_memory`, `prompt_overlay`, prose-only Texture revisions, and hardcoded Svelte/Exact app views.

This design compresses those layers into **one universal, addressable, versioned primitive — the Texture** — paired with **two cleanly separated runtimes**:

1. **Yaegi Go (the RLM runtime):** imperative reasoning, source querying, data computation, media collation, and tool staging.
2. **Exact (the presentation & visual runtime):** declarative, statically verified, cross-platform UI, typography, interactive layout, and video scene rendering across iOS, Android, `choir.news` Web, Kobo/thin clients, and headless FFmpeg broadcast streams.

### 1.1 Texture as the Abstraction of the Chat Thread (Not "Artifacts")

> "Compare with 'artifacts', which are created by chat threads. A texture is the abstraction of the chat thread. Then, the prompt bar is the input, and the agent response is arbitrary UI change. Obviously that could just mean showing text on screen — and sometimes that is what happens. Other times, arbitrarily complex execution." — owner, 2026-12-21

Conventional AI apps bolt "Artifacts" onto a linear chat transcript as side-pane attachments. Choir inverts that relationship:

- **The Exact Texture *is* the workspace / thread.** A chat transcript is just one simple projection of a Texture, not the outer container.
- **The prompt bar is the universal input** (text, dictation, live voice, uploads, `/skill-macros`).
- **The agent response is a verified Exact Texture revision:** sometimes a plain-text reply on screen, and other times an arbitrarily complex UI change, interactive chart, live scenario model, transcluded edition, media clip deck, or broadcast scene — all governed by the same `Read → Check → Commit` contract.

---

## 2. Ontology Compression: Every Persistent Agent Is an RLM Bound to a Texture

### 2.1 Collapsing Desk, Beat, and Subbeat
`desk`, `beat`, `subbeat`, editorial director, broadcast producer, and personal assistant are not distinct Go runtime archetypes. They are **all the same persistent RLM loop** operating on a root Texture (its **self-Texture**), differing along only two axes:

1. **The contents of its self-Texture** (charter, agenda, subscribed transclusions, and Exact presentation).
2. **Its capability leases** (which custodian domains or external acts it is leased to invoke).

### 2.2 Anatomy of an Agent's Self-Texture
Every persistent RLM receives Texture read/write tools on its own self-Texture. That Texture is versioned on every commit and directly defines the agent's live context when invoked:

| Section | What it holds | Doctrine tie-in |
| --- | --- | --- |
| **Charter & Prompt** | Standing instructions, role, scope, style/craft rules, inherited pattern imports | Replaces scattered prompt overlays and per-beat config rows |
| **Agenda & Objectives** | Active goals, priority order, standing schedules, open questions | Replaces separate `management_task` / beat-agenda tables |
| **Predictions (Forecasts)** | Falsifiable precommitments: claim, probability, verification test, settle-by time | Forecast stroke of [the four-stroke learning engine](../learning-engine.md) |
| **Results, Evidence & Verification** | Tool receipts, external proof links, independent outcome verdicts | Outcome stroke — **never marked by the actor itself** |
| **Measurement & Impact** | Calibration scorecard, token/compute cost, latency, estimated vs. observed impact | Lesson & Trust strokes; feeds directly back into context |
| **Transclusions & Lineage** | Addressable `story_ref` / `texture_ref` links to child RLMs, live stories, data feeds, and shared Exact pattern Textures | Recursive composition without copying state |

### 2.3 Doctrine Invariants Preserved (No Authority Regression)
Compressing agent state into Textures must **not** weaken [Choir Doctrine](../choir-doctrine.md):

- **Custodian single-writer isolation holds.** Every RLM has read/write authority over *its own* self-Texture and read-only transclusion over readable Textures. Mutating another custodian's canonical domain (publishing to Autopaper, merging code inside a capsule, spending money, sending mail, pushing a broadcast) still crosses an explicit **custodian lease + precommitment** boundary.
- **Independent scoring holds.** An agent records forecasts and lessons in its Texture, but outcome settlement references an independent external verifier (CI run, deployed proof, metric count, independent reviewer, or owner verdict).
- **Crash-restart safety holds.** A crash restart closes open obligations as interrupted; the last committed self-Texture revision is clean, inspectable state rather than an implicit mid-turn resume cursor.
- **Human legibility & supervision.** Because every agent's mind, agenda, predictions, and UI *are* an Exact Texture, the owner can open any agent in Autoradio or `choir.news` to read, edit, audit, or fork it directly.

---

## 3. The Yaegi Go ↔ Exact Bridge (and the Pattern Library)

### 3.1 What Exists Today (`origin/main` at `f22702d62`)
- Agents execute Go cells via `desk_go_eval` (`internal/agentcore/tools_desk.go`) and stage edits through `choir.CheckWrite` / `choir.TextureWrite`.
- `internal/texturedoc/v2.go` (K19 T3) defines `choir.texture_doc.v2` with 9 typed editorial blocks (`para`, `claims`, `matrix`, `timeline`, `scenario`, `clip`, `figure`, `changed`, `frame`), strict JSON validation, and fixed Exact block shapes — with no production v2 writer yet and no mechanism for an agent to author or edit Exact layout/visual code.

### 3.2 Dual-Layer Texture Payload
A Texture revision can carry:

1. **Data layer (`data`):** structured `choir.texture_doc.v2` blocks, citations, `story_ref`/`texture_ref` transclusions, media digests, and typed parameters.
2. **Presentation / Contract layer (`exact`, optional):** Pure Exact contract source (`*.contract`) declaring how `data` renders across viewports (phone, desktop web, e-ink, 16:9 broadcast frame), or an immutable **import reference** to a shared layout/pattern Texture (e.g. `lib/autopaper-article@<rev>`).

Yaegi never emits raw HTML, CSS, JavaScript, or Swift. All visual, typographic, interactive, and motion output flows exclusively through verified Exact.

### 3.3 In-Cell Yaegi Verb Surface
Every RLM interacts with Textures through one uniform verb family (replacing specialized prose-only Texture functions):

- `choir.TextureRead(addr)` — reads a Texture's current `data`, `exact` source, metadata, and resolved imports.
- `choir.TextureCheck(draft)` — runs **both** the `texturedoc` v2 data validator **and** the **Exact compiler + static safety verifier** in-cell (host-mediated, zero persistence), returning structured diagnostics so the agent iterates until clean before staging a commit.
- `choir.TextureCommit(draft)` — commits a verified, content-addressed revision (with parent hash, provenance, and precommitment link) to the custodian store.
- `choir.TextureFork(srcAddr, name)` — branches an existing Texture (data + Exact contract) into a new addressable Texture with full lineage.
- `choir.TextureTransclude(targetAddr, mode)` — constructs a typed `BlockTransclusion` / `texture_ref` referencing another Texture at `live` or pinned revision.

**Static safety gates enforced by `choir.TextureCheck` on agent-authored Exact:**
- Closed primitive surface only (layout, typography, SVG/Canvas/Visual Texture primitives, audio/video/image digests from `image_corpus` or verified local sources, declared interactions).
- Zero arbitrary network fetches, zero raw HTML/script injection, zero escape hatches to host APIs outside the Texture's declared capability bindings.
- Bounded node count, nesting depth, and frame-time/animation budget (no unthrottled loops; idle-freeze and reduced-motion compliance checked statically).

### 3.4 How This Subsumes Legacy Texture Functions
- Editing an article's prose/blocks (`choir.TextureWrite` today) becomes the common fast path: mutating only the `data` layer of a Texture that inherits `lib/autopaper-article@v2` for its `exact` layer.
- Editing a front page, interactive widget, chart, personal app, or broadcast TV layout uses the **exact same** `Read → Check → Commit` loop on the `exact` layer.

### 3.5 The Shared Pattern Library ("Mini-GitHub")
Because Exact contracts are themselves Textures, reusable visual and interactive code accumulates as a versioned, searchable, forkable library inside the Autopaper/Choir Object Graph:

- Editorial layouts (broadsheet front page, investigative dossier, live-updating briefing)
- Data visuals (financial charts, scenario sliders, timelines, comparison matrices)
- Broadcast TV templates (Bloomberg-style split stage, karaoke captions, breaking-news lower thirds, headline rails)
- Interactive mini-apps (per-user forkable tools and AppAgents)

Agents import proven patterns by content address or versioned tag, fork them to propose improvements, and share verified patterns back through publication and adoption. Both **media synthesis (understanding)** patterns (intake, discourse-vs-world-event diffs, briefing structures) and **synthesis (creation)** patterns (charts, interactive Exact apps, broadcast scenes, outbound comms formats) compound as shared assets whose value scales with usage — dogfooded on Choir's own comms in January and packaged turn-key for organizations in February.

### 3.6 Native Exact Pattern Textures for Charts (Edge-Baked Artifacts Only When Required)
Charts (`BlockChart`, `BlockScenario`, sparklines, comparison matrices) are authored as **native Exact pattern Textures** over Exact `<svg>` primitives driven by small, auditable typed datasets (`series`, `units`, `annotations`, `source_refs`) — **not** pre-rendered PNGs stored as primary artifacts:

- **Theme & viewport native:** one ~2 KB typed dataset adapts automatically to iPhone Rothko Triad/Daylight, Dynamic Type, `choir.news` desktop broadsheets, and 1920×1080 broadcast frames.
- **Frame-accurate video animation:** on the 24/7 stream, Exact chart patterns read `ProgramClock` (`frame = floor(sample / 1600)`) to animate reveals and highlight values in lockstep with spoken words.
- **Edge-only rasterization:** static SVG/PNG artifacts are rendered deterministically *from* the Exact chart Texture only for surfaces that cannot run Exact (Kobo e-ink HTML, `og:image`, social-post cards, PDF).

---

## 4. Code-First Media & Rights-Permitted Visual Pipeline

**Owner ruling (2026-12-21):** Autopaper stories never get automatic AI-generated illustrations. Real rights-permitted images (Wikipedia/Wikimedia Commons and other verified sources) are researched by the research desk; the Texture agent includes them alongside the other visuals it creates (charts, graphs, motion, interactivity) in the Texture's Exact code. `corpusd` no longer starts an automatic AI image backfill, publishing carries over only an existing non-AI attachment, and `publication_version` reads suppress `ai_generated` corpus items; existing stored rows are kept, not deleted.

### 4.1 Honest Baseline (`origin/main` at `f22702d62`)
Two concrete gaps exist today and must be closed before expanding visual ambition:

1. **No article surface renders `image_url` yet:** `corpusd` attaches `image_url` to 20/20 front stories (`25/60` in the 60-story window), but `frontend/src/lib/PublicLanding.svelte`, `frontend/src/packages/autopaper/`, `mobile/AutoradioLab/paper.contract`, and `mobile/AutoradioLab/reader.contract` render **zero** story images (`paper-model.ts` uses `image_url` only for iOS Lock Screen / PiP artwork; `internal/platform/export_html.go` emits it only in `<meta property="og:image">` and JSON-LD).
2. **AI generation is currently the only automated image producer:** `internal/platform/image_corpus_schema.go` already supports `rights IN ('cc0', 'cc-by', 'generated', 'owner-uploaded', 'source-licensed')` with full attribution fields, **but no real-image collector is wired yet**; `EnsureImage` in `internal/platform/image_corpus.go` only reuses existing corpus items or calls gateway AI generation (`gpt-6-luna`).

### 4.2 Target Visual Hierarchy (Code & Real Media First)
Visual assets for articles, interactive apps, and broadcast video follow a strict preference order:

1. **Rights-permitted real media & approved institutional graphics (primary for journalism):**
   - Automated collectors feeding `POST /api/platform/images/register` / `image_corpus` from verified public-domain and open-license sources (Wikimedia Commons/Wikipedia, NASA/NOAA/US federal public domain, Library of Congress, Openverse CC0/CC-BY, rights-cleared institutional feeds, owner uploads), researched by the research desk and attached by the Texture agent.
   - Every item stores mandatory `rights`, `creator`, `license_name`, `license_url`, `source_url`, and `attribution_text`, semantically indexed for reuse across stories.
2. **Code-generated visuals authored in Exact (+ FFmpeg for motion/video):**
   - Data charts, maps, diagrams, comparison matrices, pull-quote/headline cards, Rothko color-field compositions, and animated transitions written as verifiable Exact pattern Textures.
   - Cheaper, sharper, infinitely resolvable, and directly bound to structured story/market data.
3. **AI image/video generation (not automatic on Autopaper; selective fallback / creative technique elsewhere):**
   - Never auto-attached to Autopaper stories. Only where explicitly requested or on non-Autopaper surfaces, and always carrying `ai_generated: true` and explicit disclosure.

### 4.3 Visible Rendering & Attribution Contract
Every reader surface (Autopaper web, Autoradio Paper & Reader, Kobo e-ink, 24/7 Broadcast video) renders attached story media with crisp, non-intrusive provenance/attribution (creator + license for CC/public-domain photography; clear disclosure for AI-generated art).

---

## 5. Downstream Applications: 24/7 Broadcast Video & Markets

Both upcoming product work streams plug directly into this exact substrate without inventing parallel engines:

- **Autoradio Computational Cinematography & 24/7 Interactive Broadcast Stream (part of Autoradio — no separate product surface):**
  - Product surfaces stay disciplined: news (Autopaper), then radio (Autoradio) — and Autoradio natively includes computational cinematography rather than introducing a separate product surface.
  - **Progression:**
    1. *Simplest form (Autoradio 1.1):* turning the real/editorial images from the stories backing each Autoradio segment into a clean slideshow paced by the segment's progress directly inside Autoradio's on-air stage.
    2. *Intelligent Producer RLM (connected visual/broadcast desk with a REPL):* authors and updates live Exact scene Textures (Bloomberg-TV composition: karaoke-highlighted spoken text synced to server TTS word/sentence timings, spliced real photography + animated Exact charts/scenarios/transitions, multi-headline side rail / lower third, Rothko visual palette). Generative images and generative video serve as *constitutive elements* inside the produced stream rather than replacing the produced stream itself.
  - Headless Exact web renderer produces 1080p frames; **FFmpeg** muxes frames + server TTS audio into **HLS** (logged-out super-thin live stream on `choir.news`) and **RTMP** (YouTube Live, Twitch, Kick; then X once proven on free sites).
  - **Interactive two-way chat & safe crowd steering:**
    - Platform adapters (`YouTube LiveChatMessages`, `Twitch EventSub/IRC`, `Kick`, and `choir.news` live chat) ingest viewer messages, questions, and shared links into a **bounded, untrusted stranger-input intake layer** (zero LLM calls per raw message; per-user/per-channel rate bounds; deterministic spam/raid/slur/prompt-injection filtering).
    - **Scale-invariant aggregation:** whether 1 viewer/min or 10,000 viewers/min are chatting, intake collapses the sliding window into a fixed-size **sanitized chat digest** — selected safe viewer highlights, clustered crowd questions, aggregate sentiment/temperature signals, and candidate viewer-submitted URLs.
    - **Safe link/tip handling:** viewer-shared URLs are never rendered raw or fetched live on air; candidate tips route into a read-only research/quarantine pass so only verified claims with source provenance ever reach the broadcast.
    - **Broadcast RLM steering & two-way reply:** between segments (or on a bounded cadence), the Broadcast RLM reads the untrusted digest under taint/injection guards, projects curated viewer highlights or at-scale crowd sentiment into the Exact scene's viewer rail, lets legitimate crowd interest steer upcoming story/topic selections (within its Charter Texture, resistant to brigading), and posts verified `choir.news/pub/...` source links back into stream chat.
  - *Status: research & sizing completed in [autoradio-broadcast-stream-research-2026-12-21.md](autoradio-broadcast-stream-research-2026-12-21.md); dedicated encoder hardware (8 vCPU / 8–16 GiB RAM, not Node B) arrives in 1–2 weeks, so software foundations (native Exact charts, Yaegi–Exact `TextureCheck`, timed 48 kHz TTS) come first.*
- **Live Interactive Call Automaton (1-to-Few Sales / Solutions Briefing — Same Primitive, Faster Loop):**
  - Narrowing audience (1-to-few instead of public broadcast), shortening duration (15–30 min), and tightening the feedback loop (fast voice + WebRTC/Zoom/Meet live Exact canvas) turns the exact same Exact+voice video substrate into a **non-human-mimetic live sales & solutions automaton**: no uncanny deepfake avatar, instead a live interactive Exact Texture canvas + voice that renders tailored briefs, live `BlockScenario` pricing/ROI calculators, architecture diagrams, and real demos in real time as the prospect speaks.
  - **Hard problem in the four-stroke learning engine (explicitly noted as a future research/design challenge):** unlike CI proofs, sales outcomes are delayed, sparse, and noisy, and optimizing for short-term call warmth Goodharts into over-promising or premature discounting. Sound operation requires strict truth/capability leases (never fabricating unbuilt features or unauthorized terms), multi-horizon precommitments (verified technical accuracy, follow-up brief engagement, stage progression, closed revenue), and independent outcome settlement (CRM/calendar/payment/human audit — never self-marked).
- **Social Media Beats, Clipping & Automated Participation (Apify + Platform APIs):**
  - **Purpose:** relieve people from being forced to use social platforms directly to participate in social engagement — Choir reads, filters, verifies, clips, and (under explicit user leases) participates on their behalf, while users can still open social apps purely for convenience or entertainment.
  - **X / Twitter "Characters" AI Discourse Beat:** curated watchlist of key discourse accounts ingested via Apify / platform APIs (metered on the tape, backoff on provider refusals; no algorithmic feed scraping). The Discourse RLM compares what those characters say *and do not say* against the primary-source world events Autopaper already tracks.
  - **TikTok Reading, Attributed Clipping & Streaming:** ingest relevant creator videos + `tstt` transcripts as `world_untrusted` captures with strict creator/URL provenance; report on and clip notable videos as short attributed `BlockClip` segments with commentary and canonical links; add vertical 9:16 Exact scene layout + RTMP sink for TikTok Live alongside YouTube/Twitch/Kick.
  - **Two-phase participation rollout:** Phase 1 runs under owner/Choir accounts (read-only intake + Autopaper/broadcast reporting + owner-approved posts/replies as January A1 content marketing); Phase 2 generalizes to per-user delegated social participation under explicit user custodian leases.
- **Markets & Financial Data Feeds (foundations first, separate future stream):**
  - Custodian feeds for equities, macro/assets, crypto, and prediction markets emit typed structured series consumed by both a Markets Exact Texture app and the Broadcast Texture's ticker and chart panels.

---

## 6. Phased Sequencing (Anti-Sprawl Plan)

Build one verifiable slice at a time; do not open parallel rewrites:

1. **Slice A — Real Images & Visible Rendering (immediate visible payoff):**
   - Wire rights-permitted real-image sourcing (Wikipedia/Wikimedia Commons and other public-domain sources) through the research desk and Texture agent, with no automatic AI illustrations on Autopaper stories, and render `image_url` + provenance attribution in `choir.news` Autopaper/Landing and Autoradio Paper/Reader.
2. **Slice B — Yaegi ↔ Exact `TextureCheck` Prototype:**
   - Expose `choir.TextureRead / TextureCheck / TextureCommit` for `choir.texture_doc.v2` data + a narrow verified subset of Exact contract authoring, with compiler diagnostics returned directly to the Yaegi cell.
   - Seed the first 3 reusable Exact pattern Textures (`autopaper-article`, `chart-panel`, `broadcast-stage`).
3. **Slice C — Universal Agent Self-Texture Pilot:**
   - Migrate one existing desk/beat to hold its charter, agenda, forecasts, receipts, and scorecard inside its own versioned self-Texture, proving custodian-lease isolation and human inspection in Autoradio.
4. **Slice D — 24/7 Broadcast Streaming Research & Milestone 1 Proof:**
   - Complete compute/encoder sizing research, then build a 1080p30 headless Exact + server-TTS → FFmpeg local/HLS proof before wiring YouTube/Twitch RTMP.
5. **Slice E — Markets Data Feeds & Visual Surface Compute Prototype:**
   - Foundations-first financial/crypto/prediction-market custodian feeds, and the gated mobile compute-bounds prototype for `rothko_field` visual surfaces ([texture-as-layout-and-visual-surface-2026-12-21.md](texture-as-layout-and-visual-surface-2026-12-21.md) §3.2).
