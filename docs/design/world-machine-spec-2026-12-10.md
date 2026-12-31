# The world machine: unified architecture and four-stroke machine spec (2026-12-10, ratified 2026-12-16)

Standing: governing | kind: decided | settled-by: owner ratification 2026-12-16 closing all eight open questions in section 7; consolidates WORLD-MACHINE.md, MACHINE.md, and FOUR-STROKE-CORE.md from 2026-12-09/10

This document is the single in-repo governing specification of the world machine
(the four-stroke learning engine protocol across Autopaper, self-development,
and personal computers). It consolidates the three earlier 2026-12-09/10 drafts
(`WORLD-MACHINE.md`, `MACHINE.md`, and `redesign/FOUR-STROKE-CORE.md`),
reconciles them against [owner-rulings-2026-12-09.md](owner-rulings-2026-12-09.md)
and the TLC model check in
[four-stroke-tla-verification-2026-12-10.md](../evidence/four-stroke-tla-verification-2026-12-10.md),
and records the owner's 2026-12-16 ratification of all remaining design choices.

Nothing here is built unless [current-architecture.md](../current-architecture.md)
and section 8–9 of [learning-engine.md](../learning-engine.md) say so.
Measured code reality and the three empirical probes (steps 0, 1, 2) live in
[world-machine-checkpoint-2026-12-10.md](world-machine-checkpoint-2026-12-10.md).

---

## 1. Purpose and principles (ruled)

- **Purpose (R79):** Elevate the discourse by establishing shared reality and
  a semantic hierarchy without anyone having to win an argument, because the
  world itself is the referee.
- **Level 3 AI (R80–R81):** Level 1 is question-and-answer. Level 2 is task
  delegation (fixed prompt + compacted context). Level 3 is a learning system:
  *"the key to continuous learning is the learning, not the continuous."* Choir
  learns principally from real-world feedback (honest samples from the real
  distribution) and leverages that to learn from internal experience.
- **Naming and stack (R78, R99):** **Autoputer** is the automatic computer
  platform carrying Autopaper and each user's computer. **Autopaper** is the
  representation of a newsroom of agents. **Autoradio** consumes Autopaper.
  **The world machine** is the four-stroke learning engine protocol used by
  every desk, user, and application (including user-to-user and agent-to-agent
  messaging). A **Texture** is idea-level supervision: it always shows the
  accumulated, reduced current version, never a changelog or diff, and can
  transclude other Textures (R97, R99).
- **Primary objective (R71, R77):** Everything is scored on **nowcasting** (the
  current world model). The **past** (renamed from "history" to rhyme with
  nowcast and forecast) feeds nowcasting upstream. **Forecasting** is how
  reality tests nowcasting downstream, while honestly correcting for own-source
  sample bias.
- **Process rule (ratified 2026-12-16):** Build the full unified system — not
  throwaway thin slices — in ordered, verified phases where each phase lands
  live on the real unified hypergraph primitive, generates immediate feedback,
  and lets us course-correct as we build. Keep focus strictly on derisking the
  learning engine core before resuming Autoradio app fixes.

---

## 2. Four-stroke core and REPL bundling (R31–R41, R54–R55)

- **Core subloop (R34):** Every read or retrieval goes through four-stroke
  learning: predict before you read or retrieve, and nest the loop when a read
  or retrieval is delegated (front -> beat -> story -> research -> read). This
  lifts next-token prediction into belief space and improves it with in-context
  reinforcement learning.
- **Self-scoring + multi-directional external scoring (R35–R38):**
  - Self-scoring is allowed and encouraged alongside three external directions:
    **supervisory** (front scores beats, beats score stories), **inverse**
    (stories score beats, beats score front), and **cross-desk** (desks sharing
    a topic score each other), plus Texture desks scoring the capture desk
    against raw sources (R29, R50).
  - **Model abstraction (R38):** Cross-desk scoring means desks scoring each
    other, not model families. Scores, lessons, and trust attach to the desk.
  - **The world keeps RLMs honest (R36):** Do not over-engineer anti-gaming
    restrictions against RLMs writing scores; incoming world sources keep
    scoring honest.
  - **The key signal (R37):** Rather than scoring scores, the key signal is the
    **difference between self-scores and external scores** on the same forecast.
- **Protocol writes and code concept (R30–R32):** The REPL is ephemeral working
  memory; durable state lives on the object graph. An RLM never writes generic
  objects directly — every write passes through the four-stroke protocol. Code
  must carry the four-stroke learning concept explicitly, not only
  "precommitment records".
- **REPL bundling (R39–R41):** Four verbs — **forecast, outcome, lesson,
  trust** — define the protocol, not four standalone shell commands. The whole
  point of the REPL over bash is bundling these strokes with ordinary agent
  operations:

| Ordinary REPL action | Stroke carried |
|---|---|
| Read or retrieve (`Read`, `ReadCapture`, corpus/web search) | Forecast in the call; return is the outcome; immediate self-score (host checks mechanical found/count forms) |
| Delegate (`Cast`, `Ask`, `Feed`, `Decline`, `Escalate`, `RequestLease`) | Forecast of what the delegate will bring |
| Answer (`Report`, `Reply`) | Delegate's self-score of its own forecast |
| Receive an answer | Delegator's external score (producing the self-vs-external difference, R37) |
| Write a Texture revision | Tensed commitment (`past`, `nowcast`, `forecast`) into the graph (R23) |
| Create a child (`texture:new`, sub-RLM) | Forecast of coverage/yield plus parent's current lessons handed down (R28) |
| End of wake (`Done`, `Wait`) | Lesson with its own forecast of what it will improve (R54–R55) |
| Rely ahead of outcome (delegation, unread capture claim) | Trust extended and revised when scores return (R46) |

Bare calls remain only where no ordinary action carries them (scoring a
neighbour desk's commitment; a standalone world forecast).

---

## 3. Newsroom and capture loop (R20–R30, R46–R59, R62–R99)

- **Tree and offbeats (R21, R26, R49, R53):** Front page RLM -> beat sub-RLMs
  (with optional sub-beats) -> persistent, addressable story Texture sub-RLMs.
  A parent's forecast sets its children's ground; higher levels cast down
  surprises. Out-of-scope arrivals go to an **offbeat desk** at each level,
  from which new beats and sub-beats emerge organically. The front page is
  taught by its beats and the world, never directly by reader attention;
  readers steer their own personal editions (often via Autoradio).
- **Forecasts as subscriptions (R47–R48, R85–R88):** A forecast is a
  subscription whose edges route arrivals, introduce desks to each other, make
  them neighbours that score each other, and signal clusters to the front page.
  Quantitative forecasts (such as expected source counts) resolve mechanically;
  leaving the predicted range wakes the desk. Whether to wake is a learned,
  resource-aware probability whose value is how much it moves the nowcast in
  the right direction (measured by forecast improvement).
- **Prominence at multiple horizons (R56–R58):** Subjective 1–10 importance
  scoring is retired. Every desk predicts **prominence going forward** —
  whether there will be more news about a story, topic, entity, or idea — at
  **multiple time horizons at once** (short horizons give fast feedback; long
  horizons measure lasting significance). Surprise drives attention; capture
  density naturally carries weight.
- **Editorial composition (K27, December 31).** Each category's Exact
  Texture supplies its story order and strength of preference. Front's
  Texture weights these judgments, calibrating local scales against held-out
  outcomes. It transcludes each selected current story once. Keep all its
  contributing paths for replay. Neither a high placement nor a large
  number of mentions settles a claim about the world.
- **Capture desk and local-region compression (R29, R46, R50–R52, R59):**
  - Corroboration stays required for publishing (at least two independent
    original publishers in 24h, R20, R46, R90); trust never allows single-source
    publishing.
  - Trust matters most toward (1) the **capture desk** (calibrated trust yields
    higher compression, which is the goal) and (2) **forecasts** (calibrated
    trust creates alpha). Texture desks **never stop reading raw sources**;
    higher trust in capture simply lets them read fewer raw sources so each
    story synthesizes more total sources (R59).
  - The capture desk does not hold the full world state. For each capture it
    receives a **local region** found by embedding similarity, keywords,
    extracted entities, and graph position, whose compressed state is the story
    and beat desks' committed nowcasts, open forecasts, claims, and entities in
    that region (R51–R52). It writes how the capture collides with that region
    and states its uncertainty; Texture desks reading raw sources score it
    against the full text (R29, R50).
- **Overlap, self-citation, and lazy updates (R62, R64, R73, R83–R84):**
  - Overlapping stories across beats are encouraged when each story Texture is
    aware of overlapping Choir stories, cites and transcludes them, and surfaces
    them as related stories. Choir self-citation must rise from its measured
    near-zero baseline (1 `relies_on` edge ever vs. 503,274 `cites_capture`
    edges; [choir-self-citation-baseline-2026-12-09.md](../evidence/choir-self-citation-baseline-2026-12-09.md)).
  - Every new story cites and transcludes retrievable Choir predictions bearing
    on the event, ranked (R73).
  - Nothing leaves an event, even if an entity is party only by allegation
    (R83–R84). Old stories need not wake on every late citation: attachments
    stack lazily until queried (R84).
- **Forecast accounting, reputation, and options curve (R92–R97):**
  - Forecasts cost nothing to issue and are **never withdrawn**; a changed mind
    issues a new forecast event that supersedes the old one, while the old one
    remains and is still answered, forming an aggregatable narrative (R92).
  - Issuing a forecast implicitly stakes reputation in proportion to reputation
    held (R94). **Reputation is trust from the perspective of the Choir corpus**
    (R95); the corpus is an entity whose trust-weighted aggregate forecast is
    scored against the world as the single top-level progress measure (R96).
  - Scoring combines **carry** (belief held over the span) and **exercise**
    (stronger bonus for holding the right call at resolution), ordered
    held-to-the-end > held-then-abandoned > low-all-along or late-low; how
    carry and exercise are mixed **may be learned** (R93, R97).
- **Lessons (R8, R28, R54–R55, R75, R97):** Prompts are programs in a program
  space; lessons modify context engineering to reduce misconceptions. Every
  lesson carries its own forecast and is kept or retired by its record; the
  lesson corpus is analyzed recursively; at usage scale proven symbolic lessons
  can distill into model weights (R8).
- **Beats are general (R78, R97):** A geographic newsroom, a podcast feed, a
  code repository (Choir self-development), and the Methods desk (a
  read-bounded beat over other desks' records) all run on the same primitive.

---

## 4. The four-stroke abstract machine

Restates rulings R66–R99 as a minimal machine (originally drafted in
`MACHINE.md` and formally model-checked in
[FourStroke.tla](../evidence/four-stroke-tla-2026-12-10/FourStroke.tla)).

### 4.1 Kinds

- **Entity:** A node. People, organisations, places, outlets, software handles
  (gates, jobs, tests, hosts), the corpus, and **desks** (ruled in R74) are all
  entities.
- **Event:** A hyperedge joining a set of entities over a time span, with a
  backing. Non-local: any duration, epoch, or idea is an event (R66–R67).
  Forecasts, outcomes, and lessons are all events (R72).
- **Source:** Immutable raw material from the world, held as a capture, backing
  outcome events (R72, R89).

### 4.2 Stored relations (append-once)

1. `entity(id)`
2. `source(id, arrived_at, body_ref)`
3. `mentions(source, entity)`
4. `event(id, author, tense, span, backing_kind, intervention_mode)` where
   `tense` is one of `past`, `nowcast`, `forecast`, `backing_kind` is one of
   `sources`, `claim`, `events`, and `intervention_mode` tags
   `baseline_trajectory` vs. `post_intervention` (seam for future reflexive
   scoring). Envelope metadata stays separable from claim payload to preserve
   a future sealing seam.
5. `joins(event, entity)` — explicit hyperedge members for claim-backed events.
6. `backs(event, source)` — source attached to an outcome event.
7. `claim(event, distribution, horizon)` — author's probabilities and horizon.
8. `cites(event, event)` — authored Texture/prediction transclusion and lesson
   abstraction links (ratified 2026-12-16 as the one stored event-to-event link).
9. `horizon_settlement(forecast_event, settled_at, verdict)` — stamped once
   after `horizon + grace_buffer` (ratified 2026-12-16 to start simple while
   preserving raw append-only sources for future retroactive/advanced scoring).
10. Transport: inbox records, cursors, planned-restart marker, and epoch.

### 4.3 Instructions

| Instruction | Writes | Who |
|---|---|---|
| `arrive` | `source` and `mentions` | host |
| `attach` | `backs(event, source)` to an existing or new event | capture desk |
| `split`, `merge` | moves `backs` rows between events without losing or duplicating any | capture desk |
| `call` | `event` (`past` / `nowcast` / `forecast`), `joins`, `claim` | any desk |
| `cite` | `cites(event, event)` | any desk |
| `learn` | lesson `event` backed by events, with its own `claim` (R55) | any desk |
| `deliver`, `wake` | transport records | host |
| `boot_crash` | nothing (closes open obligations as interrupted) | host |
| `boot_planned` | consumes durable marker; runs unstored bootstrap steps once | host |

Reading, retrieving, and delegating compile to bundles around `call` (section 2).

### 4.4 Computed views (recomputable from section 4.2)

- **Outcome event span and vector:** Computed from attached sources.
- **Check (corrected from TLA+ Finding 1):** A forecast is met only by a
  **post-call source** (`arrived_at > called_at` and inside the forecast span)
  that itself mentions a joined entity — never by combining an old pre-call
  source's entity with an unrelated post-call source's timestamp.
- **Co-occurrence and containment (R68):** Shared entities and overlapping
  spans between events; no stored meta-edges required.
- **Virtual edges (R69):** Vector or keyword similarity between any two objects
  with vectors (captures, Textures, inferred compressions).
- **Neighbourhood (R51, R65):** Events sharing entities or lying near a source
  or Texture subgraph (one query serves both capture-region compression and
  Texture overlap/prediction retrieval).
- **Difference (R37):** Author's self-score minus external scores on the same
  forecast.
- **Lessons vs. trust (ratified 2026-12-16):** Two distinct projections over
  the same event tape — **lessons** are about **world modeling** (updating desk
  prompts/context), while **trust** (and reputation = corpus trust) is about
  **sources** (and desks/actors as information channels), with natural
  crossover when a media institution or public figure becomes part of the story.

### 4.5 Laws (checked by TLC in FourStroke.tla)

- **L1.** Every view in 4.4 is a pure function of 4.2 (caches allowed, never
  truth).
- **L2.** `split` and `merge` never lose or duplicate a `backs` row.
- **L3 (grace-buffered settlement, ratified 2026-12-16).** Every forecast is
  settled once after `horizon + grace_buffer` as met or lapsed (never both,
  never neither, never flipping a woken lesson); raw append-only sources stay
  preserved for future retroactive/advanced scoring.
- **L4 (strict, updated per TLC Finding 1).** No source arriving at or before a
  forecast's `call` may witness or contribute an entity to meeting that
  forecast.
- **L5.** Computing a score changes no stored row beyond the single
  grace-buffered `horizon_settlement` stamp.
- **L6.** `boot_crash` runs no bootstrap or resume instruction; `boot_planned`
  consumes its marker once and skips stored step ids.
- **L7.** Every wake traces to a new post-call source, a settled horizon
  (`clock > horizon + grace_buffer`), or a planned boot; no unbounded
  self-ratcheting wake chain exists.
- **L8.** No inbox delivery has sender equal to receiver.
- **L9 (ratified 2026-12-16).** Every published story's claims rest on at least
  two independent original publishers (R20, R46, R90); a cited Choir story
  counts strictly as the underlying external outlets beneath it.

---

## 5. Where the earlier SPINE.v3 (and parked Dec 9 lanes) does not fit

Four code lanes built on 2026-12-09 (`paper-contract`, `paper-st1-st2`,
`paper-st5`, `paper-st3a`) targeted `SPINE.v3` before rulings R62–R99 deepened
the model. Six structural mismatches keep them parked until the unified cut is
ratified:

1. `SPINE.v3` stores scores and running trust sums as truth; here both are
   computed (tables may remain only as rebuildable caches under L1).
2. `SPINE.v3` keeps commitments in a store separate from the object graph; here
   a forecast is an event in the same hypergraph, with its author as an entity.
3. `SPINE.v3` has no event-to-entity membership and no shared-graph events.
4. `SPINE.v3` computes trust strictly from scores; R72 links trust to lesson
   clusters (open #2).
5. `SPINE.v3` gives each story a single beat parent; R62/R64 overlapping
   stories require neighbourhood loads and `cites`/transclusion.
6. `SPINE.v3` treats story opening as yes/no; R64 makes it new story, update
   one or more existing stories, or neither.

---

## 6. Measurements already in hand

Summarized in full in
[world-machine-checkpoint-2026-12-10.md](world-machine-checkpoint-2026-12-10.md)
and [choir-self-citation-baseline-2026-12-09.md](../evidence/choir-self-citation-baseline-2026-12-09.md):

- **M34 self-citation:** 1 `relies_on` edge ever vs. 503,274 `cites_capture`
  edges (0 of 85,943 in 7 days).
- **Step 0 (107 hand-written claims):** Small real skill (Brier 0.2212 vs.
  0.2546 base rate), but zero improvement in the second half (0.2290 vs.
  0.2133); reading a scorecard without structured lessons did not learn.
- **Step 1 (main CI, 14 days):** Too sparse (7 new code breaks in 14 days);
  persistence dominates.
- **Step 2 (lane CI first runs):** 56% failure rate (74/133), 95% local
  gates/tests, 139 substantive failures after removing mechanical missing
  trailers — proving operational handles (gates, manifests, jobs, tests, hosts)
  are the right engineering entities.
- **TLA+ (`FourStroke.tla`):** 32.2M distinct states checked exhaustively on
  L2–L8 + L10; all 3 seeded defects caught; 2 real spec faults caught (L4
  phantom match fixed in 4.4/4.5 above; L3 late-attach flip is open #3).

---

## 7. Ratified decisions (2026-12-16) and phased build plan

All eight open design questions were settled with the owner on 2026-12-16:

1. **Score visibility:** "No hidden dossiers" is a human-privacy principle (all
   user personalization lives on the user's own computer as readable, editable
   text). For agent desks, feedback visibility is chosen empirically by what
   improves future forecasts.
2. **Lessons vs. trust:** Lessons are about **world modeling**; trust is about
   **sources** (with natural crossover when media institutions or deceptive
   public figures become part of the story). Both are distinct projections over
   the same append-only event tape.
3. **Verdict stability (TLC Finding 2):** Start simple with a short grace
   buffer after `horizon` before settling cleanly once; preserve raw sources so
   smarter predictive/retroactive scoring can layer on later.
4. **Hypergraph `cites` & capture desk:** Keep `cites(event, event)` as the one
   stored event-to-event link; count a cited Choir story strictly as its
   underlying external outlets under L9; the capture desk self-scores its own
   reads and writes structured neighborhood collisions
   (`confirms / adds / repeats / contradicts`) while Texture desks score
   capture's compression against raw text.
5. **Reflexive warnings & sealed forecasts:** Keep clean seams (`intervention_mode`
   tag + envelope separate from payload) and defer counterfactual math and
   timelock crypto.
6. **Personal vs. shared graph boundary:** Explicit publish acts for content,
   plus an opt-in path for **anonymous aggregate statistics**.
7. **Execution plan (aggressive hybrid):** Build the full unified system in
   ordered, verified phases on the single hypergraph primitive so live feedback
   lets us course-correct as we build. Keep focus strictly on derisking the
   learning engine core (Autoradio fixes wait until the learning engine is
   running autonomously).
8. **Idea-supervision UI:** Texture *is* the idea-supervision UI; no separate
   UI track needed.

### Ordered build phases (each verified live before locking the next)

- **Phase 0 — Formal check & lane hygiene (next):** Update `FourStroke.tla`
  with strict per-source L4, grace-buffered L3 settlement, and exhaustive
  supersession checks, and run TLC to pass. Mark the four Dec 9 `SPINE.v3`
  lanes (`paper-contract`, `paper-st1-st2`, `paper-st5`, `paper-st3a`)
  superseded so nothing builds on the old schema.
- **Phase 1 — Unified hypergraph primitive + REPL bundling + Choir/Methods live
  feedback:** Build the single hypergraph/four-stroke storage & query layer
  (`entity`, `source`, `mentions`, `event`, `joins`, `backs`, `claim`, `cites`,
  `horizon_settlement`, difference computation, world-model lessons, source
  trust), bundle the four strokes into REPL actions, and wire the Choir
  software (lane-CI) beat + Methods desk on that exact primitive so live Brier
  feedback starts flowing immediately.
- **Phase 2 — Capture local-region compression + Autopaper newsroom tree on the
  same primitive:** Wire capture-desk local-region neighborhood collisions,
  Texture compression scoring (keeping raw reads > 0), the hierarchical tree
  (`front` -> `beats` + `offbeats` -> persistent addressable `story` Texture
  sub-RLMs), multi-horizon prominence replacing 1–10 importance, overlapping
  stories with `cites`/transclusion + underlying-outlet L9 gate, prediction
  transclusion, and lazy late-citation stacking.
- **Phase 3 — Trust calibration, options carry/exercise learning, & personal
  aggregate seam:** Wire capture-trust raw-read dialing, corpus reputation
  aggregation, learned carry-vs-exercise curve, and the opt-in anonymous
  aggregate statistics seam for personal computers.
