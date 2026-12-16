# The world machine: unified architecture and four-stroke machine spec (2026-12-10, consolidated 2026-12-16)

Standing: undecided | kind: wanted | settled-by: owner rulings on the eight remaining open questions in section 7; consolidates WORLD-MACHINE.md, MACHINE.md, and FOUR-STROKE-CORE.md from the 2026-12-09/10 design sessions

This document is the single in-repo working specification of the world machine
(the four-stroke learning engine protocol across Autopaper, self-development,
and personal computers). It consolidates the three overlapping out-of-repo
drafts written on 2026-12-09 and 2026-12-10 (`WORLD-MACHINE.md`, `MACHINE.md`,
and `redesign/FOUR-STROKE-CORE.md`) and reconciles them against the verbatim
owner rulings in [owner-rulings-2026-12-09.md](owner-rulings-2026-12-09.md)
(R20–R99) and the TLC model check in
[four-stroke-tla-verification-2026-12-10.md](../evidence/four-stroke-tla-verification-2026-12-10.md).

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
- **Process rule (R57, R60, R63):** No thin 48-hour test slice and no two-part
  design split. Measure twice, cut once: polish and formally verify the full
  design first, then build and cut to staging cleanly.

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
4. `event(id, author, tense, span, backing_kind)` where `tense` is one of
   `past`, `nowcast`, `forecast`, and `backing_kind` is one of `sources`,
   `claim`, `events`. (Envelope metadata stays separable from claim payload to
   preserve a future sealing seam.)
5. `joins(event, entity)` — explicit hyperedge members for claim-backed events.
6. `backs(event, source)` — source attached to an outcome event.
7. `claim(event, distribution, horizon)` — author's probabilities and horizon.
8. `cites(event, event)` — authored Texture/prediction transclusion and lesson
   abstraction links (kept pending owner confirmation against R68; open #4).
9. Transport: inbox records, cursors, planned-restart marker, and epoch.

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
- **Trust and reputation (R72, R95):** Derived from the event tape (exact
  relationship to lessons is open #2).

### 4.5 Laws (checked by TLC in FourStroke.tla)

- **L1.** Every view in 4.4 is a pure function of 4.2 (caches allowed, never
  truth).
- **L2.** `split` and `merge` never lose or duplicate a `backs` row.
- **L3.** Every forecast is met or lapses at its horizon; never both, never
  neither. *(TLC Finding 2: purely computed verdicts can flip from lapsed to
  met on late attachment after the horizon — resolution is open #3.)*
- **L4 (strict, updated per TLC Finding 1).** No source arriving at or before a
  forecast's `call` may witness or contribute an entity to meeting that
  forecast.
- **L5.** Computing a score changes no stored row (except if open #3 chooses a
  frozen horizon settlement event).
- **L6.** `boot_crash` runs no bootstrap or resume instruction; `boot_planned`
  consumes its marker once and skips stored step ids.
- **L7.** Every wake traces to a new post-call source, a horizon strictly
  passed, or a planned boot; no unbounded self-ratcheting wake chain exists.
- **L8.** No inbox delivery has sender equal to receiver.
- **L9.** Every published story's claims rest on at least two independent
  original publishers (R20, R46, R90).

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

## 7. Eight remaining open questions for the owner

1. **Score visibility to acting desks:** Nov 13 Rule 2 ("no hidden dossiers"
   for listeners and agents) + R37 (return self-vs-external difference to the
   desk) vs. Dec 10 companion spec (`view:pack_score_free`, hiding subjective
   model-scorer grades behind the Methods boundary while returning mechanical
   outcomes and discrepancies).
2. **Lessons vs. trust:** R72 ("trust is represented as clusters of lessons")
   vs. Nov 14 / R95 / Dec 10 spec (lessons and multiplicative relational trust
   parameters as two distinct projections over the same event tape).
3. **Verdict stability on late attachment (TLC Finding 2, L3):** Freeze verdicts
   at the horizon as a stored event, forbid late attach/split/merge into closed
   spans, or keep verdicts computed and emit a corrective event on flip?
4. **Hypergraph edges & capture desk details:** Keep `cites(event, event)` as
   the one stored event-to-event link (exception to R68)?; does a cited Choir
   story count strictly as its underlying external outlets under the 2-outlet
   gate (L9)?; does the capture desk write scores (R35) and explicit novelty
   judgments (R50)?
5. **Reflexive warnings & sealed precommitments:** Tag intervention mode
   (`baseline_trajectory` vs. `post_intervention`) and defer counterfactual
   math for now while keeping envelope separable from payload for future
   sealing?
6. **Personal vs. shared graph boundary:** Strictly explicit publish acts only,
   or opt-in anonymous/aggregate learning signals from personal computers?
7. **Cut order (R57/R60/R63):** Once 1–6 are answered and `FourStroke.tla`
   exhaustively checks supersession + per-source L4 + chosen L3, cut Autopaper
   + Choir beat + Methods together on the unified primitive, or wire the
   unified primitive to the live lane-CI + Methods stream first before cutting
   over Autopaper's newsroom tree?
8. **Idea-supervision UX (R97) & Autoradio banal fixes:** Keep Autoradio
   bugfixes/upgrades running in parallel (amending R44–R45) while parking
   new idea-supervision UI until the engine lands, or design the idea-supervision
   UX in parallel without touching app code yet?
