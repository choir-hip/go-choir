# Choir system definition: the three levels, Autoradio, Exact Textures and Choir Desk (2026-12-24)

Standing: undecided | kind: wanted | settled-by: owner review of the 2026-12-24 direction and the implementation proofs named in §7; nothing in this document is built unless it says a part is built today

This document records the owner's system direction of 2026-12-24 in one place,
so the active design lanes and the SDLC work read one frame rather than
several. It is a design definition, not a landing: no behavior changes here.
It continues or revises the designs listed in §7 and records where each one
stands on disk.

## 1. The frame

The ladder is **Autoputer → Autopaper → Autoradio → Autocapital** (owner:
"this was always the view"). Autoputer is the automatic computer that builds
Autopaper; Autopaper is the public record that builds Autoradio; Autoradio is
the distribution and listening surface that builds Autocapital, the ledger
that distributes credit to content producers and to people who contribute
inference of their own (on-device inference, or an inference subscription
such as ChatGPT or another provider connected to their account). The purpose
is to **elevate the discourse** and take part in the world's conversation
about AI and the future.

### 1.1 The three levels of AI use

The levels are already recorded in [owner-rulings-2026-12-09.md](owner-rulings-2026-12-09.md)
R80–R82 and summarized in [world-machine-spec-2026-12-10.md](world-machine-spec-2026-12-10.md) §1
and [world-machine-checkpoint-2026-12-10.md](world-machine-checkpoint-2026-12-10.md) §1.

- **Level 1** — question and answer, and writing assistance. Listing and
  retrieving what exists, reading, drafting.
- **Level 2** — task delegation, from one-minute jobs to large agent research
  swarms, and ordinary chatbot interaction (the prompt bar: send a message,
  get a reply, in a normal chat loop).
- **Level 3** — cybernetic systems: learning systems that continuously
  optimize explicit objectives. The owner's earlier recorded wording: "the key
  to continuous learning is the learning, not the continuous... continuous is
  just the density of events." This is where general-purpose natural language
  lets complex objectives be compressed and adapted at inference time.

A big part of why AI is often disappointing is that most use is Level 1 or
Level 2 (both useful, neither by itself driving great impact). The power is
Level 3. Choir is meant to give people **control of the algorithm that
controls their thinking**: the algorithm is readable, editable and versioned,
and can be applied to their own enterprises and endeavors, and shared and
built on with other people.

### 1.2 Top of funnel, the growth team, and external platforms

- The **global radio** is the top of funnel: one shared 24/7 stream for
  logged-out listeners. It is the shared segment pool; logged-out listeners
  skip and queue segments and get per-user assembly, never per-user
  generated scripts or inference.
- **Automated comms, marketing and sales** is Choir productizing its own growth
  team: first Choir's growth, then the same machinery for members and their
  enterprises (for example a one-off live visual Autoradio in a Zoom sales
  call that learns continuously). This is not a pivot; it is the next use of
  the same substrate.
- **External social platforms** are how we meet users where they are. They are
  expected to change terms or block; by then Choir and Autoradio are meant to
  have their own growth momentum. Interoperability is natural: news covers
  relevant information from around the world. Keep two axes separate:
  - **distribution adapters** (posting/responding on external platforms) —
    temporary bootstrap; thin adapters over Choir's own substrate so switching
    or losing a platform costs reach, not the product;
  - **content interoperability** (podcasts, YouTube videos, web articles and
    documents ingested as Exact Textures with external authors) — permanent and
    foundational.
- **Collaboration** is the value hinge: the move from content consumption to
  production. Responses are textures in the same author/texture graph.

### 1.3 Trust is the Autocapital primitive

Owner direction (2026-12-24): the fourth stroke of the learning engine, **trust**,
is the Autocapital primitive. We allocate credit for transcluded sources and
for providing inference; trust credits should also apply to internal desks as
an economy of compute, so desks are compute-efficient while improving quality.

The seam already exists in part: [learning-engine.md](../learning-engine.md) §4
defines trust as what is given ahead of the outcome (relational: who, whom, for
what; it decides compression, forecast weight, audit and authority);
[autocapital-compute-credits-and-source-matching-2026-12-20.md](autocapital-compute-credits-and-source-matching-2026-12-20.md)
§5.5 already weights the source pool by `CorpusReputation` (K9 settled-outcome
trust), and Autocapital runs the four strokes on contributor workers (trust =
audit rate and hold).

The generalisation and its constraints:

- **Keep trust and credits distinct.** Trust is a relational prediction and
  grant of authority ahead of the outcome; credits are a scalar ledger of
  verified contribution and spend. Trust **allocates** credits and autonomy;
  trust is not itself spendable currency.
- **External credits** (source-match pool, verified inference work) belong to
  the Autocapital ledger: measured, independently verified, never money in
  beta.
- **Internal desk budgets** are non-transferable compute accounting (model
  calls, search, VM time) allocated by earned trust and stakes, recorded per
  outcome, and never convertible to external credits (no self-dealing or
  arbitrage). Scores, lessons and trust attach to the desk and task class, not
  to a model or a computer.
- **Quality is settled externally** (requester criteria or the world outcome;
  calibrated forecasts, publication acceptance, story quality), never
  self-scored. Efficiency is **settled quality gained per credit spent**, not
  fewer calls for their own sake.
- **The desk's compute-vs-quality choice is a forecast.** Before work a desk
  declares planned spend and expected quality/reliability (with stop
  conditions); after the outcome both calibration and reliability are scored,
  and trust sets the next budget and autonomy. Accurate "worth spending more"
  calls earn headroom; optimistic overspend loses trust; cheap equal quality
  builds trust. Keep an explicit exploration share (owner/management
  authorised) so pure efficiency-maximising does not starve learning the
  frontier.
- **Guardrails.** Use diminishing/clamped trust influence (Autocapital already
  clamps `rep`), quality-per-credit rather than volume, and the independence
  rules (origin, ownership groups, self-citation excluded) so a desk
  transcluding sources cannot award itself source credit and trusted desks do
  not compound without bound. Internal budgets are an economy of earned
  allocation and observability, not the forbidden arbitrary per-call rate cap:
  if calls are too many, fix the caller or earn the budget.

## 2. Actors and inference placement

Owner decisions (2026-12-24):

| Actor | Inference and personalization |
| --- | --- |
| Logged-out web listener | **No per-user inference or generation.** Server-side embeddings in hybrid search only. Plays the global 24/7 stream and gets per-user assembly: skip and queue over shared, already-synthesized segments. No per-user script. |
| Logged-in web/mobile listener | The user's own readable/editable algorithm and the Autoradio desk; prompt bar is cloud-based first, then local where useful. |
| Logged-in mobile app | Local inference is kept and bundled with **customized learning** (on-device models plus a personalized algorithm). Existing local inference code is not thrown away; it belongs with account holders and the mobile app, not with top-of-funnel logged-out web. |
| Choir platform | Global stream production, sharing/memoized segments, cloud inference for the logged-out stream, organic/content desks. |

Consequence to reconcile on disk: the signed-out local-only turn path of
[K21 O3](../changes/2026-12-21-k21-o3-signed-out-local-voice-turns.md) was
built as the opposite (signed-out turns answered by the phone's own model with
no desk). The owner's direction keeps the local inference code but re-homes it
to account holders on mobile; the logged-out web path becomes the shared
stream, per-user assembly and server hybrid search. This needs an explicit
change before either path is extended.

The 24/7 stream already has technical research in
[autoradio-broadcast-stream-research-2026-12-21.md](autoradio-broadcast-stream-research-2026-12-21.md):
no HLS/RTMP/chat-intake code exists, Node B cannot run the encoder (a
dedicated encoder host/CDN is needed), YouTube chat polling is quota-limited,
and `internal/speechcache` returns audio with no timing metadata. Good
transitions and pronunciation on the global stream need shared/cloud
production, not browser local inference; per-user assembly over an arbitrary
skip/reorder needs a deterministic transition contract (stingers, bed or
pre-rendered boundaries) that does not run inference.

## 3. Autoradio as a full chatbot (Levels 1–2) and the Level 3 layer

Owner clarification (2026-12-24): when the owner says Autoradio should have a
full chatbot, that means the **Level 2 prompt bar must work as an ordinary
chatbot** — a normal conversational surface with turns, history, targets and
the chat log. **Level 3 is not a chatbot in the owner's view**: it is the
continuous-learning/objective layer (readable and editable algorithms, the
global radio objective, learning from outcomes) that sits behind Autoradio and
chat. Do not model Level 3 as or force it into a conversational UI.

- **Level 1 — search.** Search has been overlooked; it is how users list what
  exists and browse intelligently. Today there is launcher/paper search,
  document find, and the public `/api/platform/publications/ask` route
  (keyword + vector over published stories, no model call). The direction is a
  cloud-based search/listing surface over published content, takes/Salon,
  shows, documents and people, with logged-out web using server embeddings in
  hybrid search and no per-user inference.
- **Level 2 — the prompt bar as an ordinary chatbot.** It must work as a
  full chatbot: send/receive turns, history, retries, attachments/macros,
  target selection, voice + transcribed text. Significantly improve it, built
  cloud-based first, then see what can be done locally (rather than a
  local-first design).
  For a signed-in user, the prompt bar hits their Autoradio desk, which
  responds in voice and with transcribed text in a **chat log view that
  extends vertically up above the prompt bar**. The current chat surface is a
  disjoint full-screen sheet ([chat.contract](../../mobile/AutoradioLab/chat.contract)
  anchored at `top=0` and stopping above the prompt bar) that leaves a "bare
  midriff" of other page content. It should become a continuous vertical
  extension above the prompt bar (and a Rothko field, per the design system,
  not a plain rounded sheet).
- **Active context.** The Autoradio desk should have the user's active
  context: what they are or were listening to (including paused state and
  position), and what Texture stories/documents are loaded or active. The desk
  already receives the queue block (`Playing: ... seconds in`, upcoming) in
  `internal/agentcore/api_autoradio.go` `describeQueue`; paused vs playing and
  open/active story context are not yet an explicit packet. Context is data,
  not instructions (the listener fence stays).
- **Target routing.** Default target is the Autoradio desk. The chat target
  menu already lists addressable desks (`Autoradio`, `Research`, `Texture`,
  `Management`) in [chat-types.contract](../../mobile/AutoradioLab/chat-types.contract)
  and the 2026-12-20 design already says the chat surface addresses desks and,
  where a Matrix host is present, human rooms. Extension: direct chat to the
  **agent of a Texture story** (to comment on/respond to it) and to another
  **human user** through the hybrid-encryption Matrix chat. Exact semantics of
  a story agent, permissions and cross-tenant boundaries are still to be
  defined.
- **Level 3 (not a chatbot).** User algorithms are readable/editable Exact
  Textures; the global radio objective is likewise a transparent readable
  texture, with precommitted metrics and an auditable change record (the
  learning engine's forecast/outcome/lesson discipline). "Objectives
  compressed and adapted at inference time" must not become ungoverned
  objective drift. Level 3 is the learning/objective layer behind the radio
  and chat, not another chat surface.

## 4. Exact Textures as the universal substrate

### 4.1 Notebooks and takes cease to be special cases

- **Notebooks** and **takes** become **Exact Textures with particular payload
  types**, intelligible as textures: code with a human-readable written
  document, version-controlled together.
- The notebook is already one Texture document per listener
  ([AUTORADIO-NOTEBOOK.md](../reference/AUTORADIO-NOTEBOOK.md)) but with its
  own grammar (`internal/notebook`) and special owner
  (`internal/textureowner/notebook_owner.go`). Generalizing it to a typed
  texture payload retires the special case.
- Notebooks as code make user algorithms expressive: they can encode symbolic
  relationships, not only sentiments. That needs a clear grammar/sandbox,
  revision semantics and evaluation/settlement rules.
- **Takes** today are platform `choir.take` records (audio + transcript out of
  voice recording, outcomes, report/block moderation —
  [AUTORADIO-TAKES.md](../reference/AUTORADIO-TAKES.md)). As Exact Textures with
  audio + transcript payloads they become user-authored written textures with
  voice embedded, playable alongside the visible transcript and readable by a
  research desk RLM. A take can be revised: new recordings of the same point
  encode conceptual and rhetorical development in one artifact over time.
- **Magazine** is built for user-authored text essays (`section=opinion`,
  `magazineBands`, byline, `responds_to` —
  [2026-12-21-autoradio-1-3-magazine-surface.md](../changes/2026-12-21-autoradio-1-3-magazine-surface.md));
  **Salon** is the proposed Autopaper section for user-voiced speech takes,
  browsable and searchable by skimming transcripts.

### 4.2 Authors, responses, external authors, notifications

- Textures have authors; authors are addressable with responses. Agents and
  texture-desk RLMs write Autopaper stories; users write/speak Magazine and
  Salon pieces; podcasts, YouTube videos, web articles and documents are
  additionally defined as Exact Textures with **external authors**.
- **Responses are themselves textures.** Responding to a podcast clip engages
  that external author; if they make a Choir account, they get a notification
  when someone responds. Notifications are not built yet (they go with chat
  and response textures).
- Gap in the current type: `types.Document`/`Revision` distinguishes only
  `AuthorKind` (`user` | `appagent`) and a free-text `AuthorLabel`
  ([texture.go](../../internal/types/texture.go)); it has no stable
  addressable author/entity id and no external-author kind. Opinion pieces
  already parse `responds_to`/`parents` metadata, which is the seed for
  response textures.
- Own-story transclusion is not yet wired: no published story cites an own
  Choir story (0 of ~89,600 published source entities; Texture has no own-page
  reference path), so the reader's nested live Texture field never fires.
  Own Textures/stories are already saved in the corpus: do not redundantly
  capture them like web pages; cite/transclude them directly from corpus
  (owner, 2026-12-24). See
  [no-published-story-cites-an-own-choir-story-2026-12-24.md](../problems/no-published-story-cites-an-own-choir-story-2026-12-24.md)
  and `lane/story-transclusion`.

### 4.3 Docs as Exact Textures and the Choir Desk RLM

- Each doc should be an **Exact Texture, readable and listenable**, and
  automatically revised tracking GitHub (a repo doc is versioned with the
  code it describes). The Choir Desk RLM synthesizes understanding across the
  docs and code and writes/updates new textures that report on docs and code
  changes.
- This is a **general pattern for any git repository**: adding another GitHub
  repo makes a full desk for that repository. Choir Desk is the first repo
  desk, not a one-off app.
- On disk today ([choir-desk-rlm-api-v0-2026-12-22.md](choir-desk-rlm-api-v0-2026-12-22.md)):
  Choir Desk v0 is a shared Exact page over a shipped snapshot
  (`scripts/choir-desk-snapshot.py`), with a read-only doc preview and
  local Listen; there is no live route, no Go RLM, and no self-Texture yet.
- **Owner ruling (2026-12-25):** Choir Desk visualizations (`chart`, `graph`,
  `scene`, interactive stepping via pure `StateAt`) are specified as
  **`choir.texture_doc.v4`** (lock `4.0.0`; `3.0.0` is taken by
  `BlockTransclusion`, landed in `bebdbc0a6`). Converting Choir Desk to produce
  actual custodian-accepted `v4` Textures is the primary evaluation proving
  Exact Textures work end to end
  ([texture-doc-v4-visualizations-2026-12-25.md](texture-doc-v4-visualizations-2026-12-25.md)).
- Constraints to define: public vs private repositories (never publish private
  content or operational records), provenance/pinned revision, author
  identity, quote tests, and who may run a repo desk (custodian boundary).

## 5. Choir Desk and repository desks in the interface

Owner direction (2026-12-24):

- Choir Desk ceases to be its own row in the Simplex menu. It becomes an
  **icon like the other pages in the 3×3 grid**.
- Since it is another page, it sits on **page 2** of that grid. The grid of
  icons **swipes left/right like a mobile homescreen**, revealing more apps.
- **Adding another GitHub repo makes a full desk for that repo**, and that
  desk appears in the same grid.

Not built; the current Exact Web/AutoradioLab work is owned by the parity
orchestrator's lanes. This belongs in the design-system/Exact Web
implementation queue after the Rothko field redesign.

## 5.1 Rothko fields: paint tiers and the veil (owner direction, 2026-12-24)

Owner feedback on the field redesign screenshots:

- The ragged field borders look good, but the **interior must be mottled
  brushes, Rothko-esque** across the whole rectangle: overlapping translucent
  painterly strokes with bristle marks and dry patches, undercolour breathing
  through. A flat-colour interior is not the full-fidelity field.
- **Progressive paint tiers** by available resources:
  - **T2 full resources** — brushed mottled interior (design: one painted-stroke
    texture, recoloured per theme, each field showing its own part of it; no
    WebGL and no repaint on scroll; strength middle by default, solver lowers
    it where small text would lose contrast; design agreed by both models and
    measured before landing).
  - **T1 low resources** — today's flat interior with ragged translucent edges
    (the `mv.png` version). This is the floor shown in the running landing
    (`mv.png` style), not the default when resources permit.
  - **T0 print / e-ink** — flat.
- **Translucent fields ("veil")**: a field over other content lets the page
  show through the paint, more at the ragged edge and less under the words so
  text stays readable. It is thinner paint, not a blur effect. Weak devices,
  reduced-transparency requests or e-ink fall back to the same opaque field.
- **All rects/rounded rects are Rothko fields on every platform and theme**,
  including the native iPhone/Android Simplex menu, reader sheets, bottom bar
  and cards; native Liquid Glass and the last rounded plates are gone. The
  Simplex menu uses Rothko fields on all platforms (owner, 2026-12-24).
- The earlier "wavy flags" appearance was the low-resource contour; the
  content-addressed painted-edge redesign and brushwork tiers replace it.

## 5.2 Automatic resource detection, fast theme and accessibility (owner direction, 2026-12-24)

Owner report: `choir.news` works on an old 32-bit Android phone (Samsung Galaxy
A13, Android 14, One UI 6.1, Chrome 159.0.8154.112) but is slow and stutter-y.
The owner asks for automatic client-side resource detection that puts weak
devices on a fast theme, general UI performance improvements, and radically
scaled-down resource use for accessibility (full Rothko fields/brushwork and
SVG filters are expensive on old phones).

Direction:
- **One shared automatic tier decision** across the signed-out landing,
  `/exact/`, Autopaper and Autoradio (and later native apps). Signals include
  `navigator.hardwareConcurrency`, `deviceMemory` (do not rely on <=2 GB alone:
  the A13 class reports 4 GB), `connection.saveData`/effectiveType, reduced
  motion/transparency, WebGL2 support, and adaptive late-frame/INP sampling
  while scrolling.
- **Fast mode** uses the flat/near-flat T0 paint (no SVG filters, brush
  textures, WebGL, backdrop-filter or large shadows), static/short Simplex,
  launch and scroll motion, and general UI savings (lazy/contained images,
  CSS containment/`content-visibility`, smaller DOM/paint work). Explicit
  accessibility settings are respected; full-fidelity T2 stays for capable
  devices. Fast mode does not change the audio path.
- Measured so far only on a simulated slow phone (busy Mac, graphics not
  slowed): Autopaper scroll 31 -> 57 fps, longest freeze 1133 -> 84 ms,
  slowest menu tap 1208 -> 408 ms. A real Galaxy A13 test is owed.
- This follows the radio-in-the-browser principle: the browser is the
  universal delivery surface (old Android, Kobo, iPhone, desktop, signed-out
  and signed-in), so lowering resource requirements is both accessibility and
  distribution, not an afterthought.

## 6. Where the documents live

- This document is the single owner-direction/system definition for the
  2026-12-24 direction. It points to existing design docs rather than copying
  them:
  - [big-picture.md](../big-picture.md) — the plan; [choir-vision.md](../choir-vision.md) — north star; [choir-doctrine.md](../choir-doctrine.md) — apex doctrine.
  - [autoradio-learned-document-2026-11-17.md](autoradio-learned-document-2026-11-17.md) — per-listener notebook (continued in §4.1; special grammar to be generalized).
  - [autoradio-broadcast-stream-research-2026-12-21.md](autoradio-broadcast-stream-research-2026-12-21.md) — 24/7 stream research (referenced in §2).
  - [autoradio-gzhel-swipe-chat-and-scripta-unification-2026-12-20.md](autoradio-gzhel-swipe-chat-and-scripta-unification-2026-12-20.md) — chat surface design (the full-screen sheet is superseded in part by the vertical chat log in §3).
  - [autocapital-compute-credits-and-source-matching-2026-12-20.md](autocapital-compute-credits-and-source-matching-2026-12-20.md) — compute credits (the producer + inference-provider credit split in §1).
  - [choir-desk-rlm-api-v0-2026-12-22.md](choir-desk-rlm-api-v0-2026-12-22.md) — Choir Desk v0 shapes/roadmap (general repo-desk pattern in §4.3).
  - [texture-doc-v4-visualizations-2026-12-25.md](texture-doc-v4-visualizations-2026-12-25.md) — `choir.texture_doc.v4` (lock `4.0.0`) visualizations (`chart`, `graph`, `scene`), pure `StateAt`, and Choir Desk custodian conversion spec.
  - [one-write-verb-for-exact-textures-2026-12-23.md](one-write-verb-for-exact-textures-2026-12-23.md) — one Write verb for Exact Textures (typed payloads extend this).
  - [owner-rulings-2026-12-09.md](owner-rulings-2026-12-09.md) — R80–R82 the three levels.
  - [sdlc-pathway-2026-12-24.md](sdlc-pathway-2026-12-24.md) — staged process proposal (Paper throughput as top priority/evaluator not blocker, orchestrator ownership, docs workflow, landing cadence), not yet on `main`.
  - [no-published-story-cites-an-own-choir-story-2026-12-24.md](../problems/no-published-story-cites-an-own-choir-story-2026-12-24.md) — open problem record for own-story transclusion (fix in `lane/story-transclusion`).
- Update [docs/README.md](../README.md) pointer and the affected existing docs
  in the same change that this direction settles further. Each repo doc is
  itself intended to become an Exact Texture tracking GitHub (§4.3).

## 7. Built, partly built, not built

- **Built:** Magazine (`section=opinion`), chat surface and addressee desk
  menu (not the vertical extension or story agent semantics), launcher/paper
  search and public ask route (keyword + vector), 24/7 stream research (no
  stream code), notebook as Texture document (special custodian), takes server
  routes (separate `choir.take` objects), Choir Desk v0 page + snapshot +
  doc preview/listen, `BlockTransclusion` lock `3.0.0` (`bebdbc0a6`), Rothko
  field visual surface and content-addressed fields on landing/Exact Web.
- **Specified or in review (2026-12-25):** `choir.texture_doc.v4` (`chart`,
  `graph`, `scene` + pure `StateAt`, lock `4.0.0`) is specified in
  [texture-doc-v4-visualizations-2026-12-25.md](texture-doc-v4-visualizations-2026-12-25.md)
  (`1ce63e5ec`; Choir Desk conversion is the Exact Textures evaluation) with
  V4-1 code in Round-2 RED; research/texture RLM vision (`choir.ViewImage`,
  deskprotocol `27.0.0`) is in two-seat RED; podcast discourse baseline
  (`PD-0`) and podcast density/multi-voice rotation lanes are active. The
  2026-12-25 work plan is
  [choir-work-plan-2026-12-25.md](choir-work-plan-2026-12-25.md).
- **Not built:** global 24/7 stream encoder/segment pool, per-user segment
  assembly/skip/queue, cloud-first prompt bar chat with vertical log and active
  context, server hybrid search with embeddings as a user-facing Level 1
  surface, notebooks/takes as general typed Exact Textures, response textures
  and addressable authors, external author ingestion, notifications, Choir Desk
  RLM custodian-written v4 Textures/self-texture, repo desks, menu page-2
  swipeable grid, account linked inference subscriptions, growth/comms/sales
  automation.

## 8. Open decisions before SDLC steps

1. Re-home signed-out local turns (K21 O3): keep peak local inference only for
   logged-in mobile or remove the signed-out path.
2. Transition/assembly contract for per-user skips/queues over the shared
   segment pool: see §10 (shared transition bank + deterministic assembler;
   server-computed connectives, public/private pools, graph/vector
   permutations, music/SFX, offline) and §13 for what remains open.
3. Author identity model: stable author ids/entities and external-author kinds
   for addressable responses and notifications.
4. Typed Exact Texture payload schemas for notebook/algorithm and voice take,
   and how code + human-readable prose share one version history.
5. Story agent semantics and target permissions (story desk vs story author
   vs tenant boundary); human Matrix DMs beside desks.
6. Public/private repository boundary and custody for repo desks and Choir Desk
   RLM-written report textures.
7. Global stream objective and chat-health proxies: readable objective
   texture, precommitted metrics, limits on attention/impact/sales
   optimization, and what is explicitly out of scope.
8. Credit accounting split: verified public work (producer credits, shared
   segment synthesis) vs. personal inference allowance and linked subscription
   contributions.
9. Interface: page-2 swipeable 3×3 grid and Choir Desk icon; how a new repo
   desk appears in it.

## 9. Undo

Docs-only change; revert the commit to remove this document and any pointer
updates.

## 10. Radio vs station: transitions, music, signposting and offline assembly (owner direction, 2026-12-24)

Owner framing: the **24/7 global stream is a station** (one shared broadcast,
shared segment pool and data feed — useful infrastructure, not the exciting
product). **Autoradio is the radio**: personal, interactive, context-aware and
choosing with the listener's own readable algorithm. Doing it in the browser
is the distribution advantage, which is why resource requirements are reduced
so aggressively (§5.2).

The transitions, music, sound effects, signposting and looping that make a
programme feel cohesive rather than disjointed are a first-class shared
artifact, not an accident of the continuous stream:

- **Three layers, one deterministic assembler:** (1) memoized content segments
  (speech clips keyed by content digest/voice/engine with head/tail
  metadata); (2) a shared **transition bank** of content-addressed assets —
  stings, beds, crossfades, category/tone bridges, signposts, loops,
  intros/outros, SFX; (3) a deterministic assembler mapping an ordered
  segment list to an audio schedule using segment metadata and join rules.
  It runs **no per-listener inference**; skips/reorders are pointer/rule
  changes and work offline.
- **The station is the reference renderer:** the global 24/7 stream produces
  and validates the transition corpus; logged-out per-user and offline
  playback reuse its units. Connectives may be computed **server-side**
  (shared computation, not per-user inference) and memoized.
- **Two pools:** a **public/shared** transition grammar and bank for the
  station and logged-out listeners, and **private** account/Autoradio-desk
  transitions generated for a signed-in listener. Private connectives are not
  anonymously reused in the public stream without explicit opt-in or
  publication as a texture; aggregate style learning only where consented.
- **Graph walk + vector arithmetic → deterministic permutations:** derive the
  relation class from the existing citation/entity/response/event/forecast
  graph (same event, shared entity, response, forecast outcome, same beat,
  contrast, unrelated); only assert relations the graph supports (causal
  connectives only with an edge; otherwise neutral). Store embeddings give the
  transition vector (`B - A`), nearest prototypes, shared-entity salience and
  distance/divergence for emphasis, lead clause and tone. Hash `(A digest, B
  digest, relation class, graph path signature, vector bucket, voice, engine)`
  to select among template families, phrase/entity slots, clause order,
  brevity/tone, music bed/sting/SFX, host voice/pace — a high number of stable
  permutations per pair, cacheable and non-repeating across pairs.
- **Music/SFX:** programmatic/generative music renders to stems/loops with
  sample-exact loop points, loudness and speech ducking; user-created music
  and sound effects enter the same content-addressed registry with attribution
  and licence. Signposting uses per-segment head/tail variants rendered at
  publication plus pre-rendered generic connectives/stings, not per-listener
  script synthesis.
- **Offline logged-out listeners:** cache segments plus the compact transition
  bank and assembly metadata; the deterministic selector runs offline, with a
  universal cached bridge/stinger fallback for anything missing (no dead air).
  Cache budget on old Android/Kobo is a constraint.
- **Timing:** timed TTS (phoneme/word durations, e.g. Kokoro `pred_dur`)
  remains the gap from [autoradio-broadcast-stream-research-2026-12-21.md](autoradio-broadcast-stream-research-2026-12-21.md)
  for sample-exact beds/ducking/karaoke/24/7 frame sync.

## 11. Voice, TTS and serving inference placement (owner direction, 2026-12-24)

Current state:
- On-device iPhone Kokoro 82M Core ML (`af_heart` default, 54 voices in the
  Core ML pack, ~350 MB); browser `mesm-tts` WASM Heart (distilled from
  Kokoro) and Phonon voices served static at `/mesm-tts/`; Kobo/Android use
  TinyVoca/on-device. Server `internal/speechcache` has `CommandSynthesizer`
  (`CHOIR_TTS_CMD` and friends) and `/api/autoradio/thin/speech/{entry}`, but
  no host has `CHOIR_TTS_CMD` configured (so server synthesis is 503) and
  timing metadata is absent.
- Size ladder (documented sizes): mesm-tts package (~0.7–2.3 MB) < TinyVoca
  (8.7–25.8 MB) < Phonon 31M (55–64 MB GGUF / 173 MB Core ML pack; 31M, not
  30B) < Kokoro 82M (~350 MB Core ML). Quality ordering is **not measured**:
  mesm Heart is distilled from Kokoro and carries Phonon voices; no listening
  comparison exists.

Owner direction:
- **mesm Heart is good enough** down to 32-bit Android (and worth a cheap Kobo
  test; TinyVoca was too large there). Tiny models will improve; native app
  users can do better locally. There is no reason to spend platform CPU on a
  Kokoro TTS service now — **voice pronunciation is not the bottleneck**;
  throughput, architecture, features and design come first.
- The Kokoro-on-x86 benchmark is stopped/deprioritized; gather TTS/Kokoro
  quant/fine-tune data only opportunistically when it does not interfere.
  Notes stay on `lane/kokoro-tts-service`; 1.5 GB of models on
  `node-a:/var/lib/private/kokoro-bench`.
- The **24/7 global stream** still eventually needs deterministic timed TTS
  computed as an important data feed shared across listeners, but it is not
  the focus for the next few days.
- Stop chasing TTS models above Kokoro/Phonon: the next rung for interactive
  logged-in voice is a **full-duplex multimodal LLM voice-interface agent**
  (listen/think/speak with barge-in), not a bigger TTS model. It cannot be the
  shared station voice because per-listener agent speech breaks memoization.

## 12. Learning from logged-out behaviour and data credits (owner direction, 2026-12-24)

The owner: we can and should learn from logged-out users — **attention,
skips and selection** — and can give credits to users who contribute their
anonymized data.

- **Signals:** server-observed thin-client playback (chunk-fetch pacing, not
  client claims), skips, completion, queue selection and return/selection
  events; k-anonymous aggregation (existing Autocapital rules: k>=5,
  quantization, day buckets, per-account/device caps, no raw identity in the
  training set). Selection tells pacing/ordering/transition taste; attention
  and skips tell quality. Do not let raw attention be the only objective
  (clickbait/Goodhart); pair with chat-health/completion/return proxies and
  the readable objective/precommit discipline.
- **Data credits:** opt-in contribution of anonymized events earns credits in
  the Autocapital ledger (payout identity separated from data; deletion/export
  respected). Pay for **marginal usefulness** (novelty/coverage/validation),
  not raw event count — otherwise farming/sybil; use server attestation and
  caps. Not money in beta; an owner-act pool.
- **Learning transitions from a full LLM desk:** the signed-in Autoradio
  desk's LLM is the **teacher for style/structure** (pattern, not private raw
  outputs); private account transitions stay private. Two **students**:
  1. a **symbolic transition policy** — graph/embedding features (relation
     class, shared entity, vector delta, story length/tone, head/tail
     metadata) → deterministic selector over templates, slots, stings,
     music/voice/pace; explainable, server/offline runnable;
  2. a **small continuous scorer** — tiny model scoring/ranking the candidate
     permutation space from embeddings, shared and cached by context digest
     (same context -> same transition; not per-user generation).
- **Training flow:** teacher distillation / behaviour cloning on public pairs
  gives the initial policy; logged-out attention/skip/selection outcomes
  evaluate variants online (bandit/A-B, off-policy evaluation), producing
  versioned policy artifacts with rollback and precommitted claims. This is a
  Level 3 loop: forecast expected attention/completion per variant, outcome
  from logged-out listening, lesson = policy update, trust = variant freedom
  earned.
- Public transition pool only for shared evaluation/training; private desk
  connectives stay out unless explicitly published as textures.

## 13. Open questions carried into implementation

- Transition bank specifics: target number of variants per relation class,
  music/SFX licensing and user-created music rights, cache budget for offline
  A13/Kobo, when timed TTS is built.
- Data-credit pool: consent copy, legal/privacy review for logged-out
  anonymized data, exact credit formula and owner-act funding.
- Fast mode: real Galaxy A13 measurement after landing; whether an explicit
  accessibility override is offered beside automatic detection.
- Voice: when/whether to revisit Kokoro service or full-duplex voice agent
  after the next wave; Kobo mesm Heart test if cheap.
- All earlier open decisions in §8 remain unless superseded by §10–§12.
