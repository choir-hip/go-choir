# Unified 3-Cast Desk Network Architecture (2026-12-30)

Standing: governing | kind: decided | settled-by: owner direction 2026-12-30 (unified 3-cast structure across every desk, individual REPL cast retrieval, Capture Desk owning & learning System 1/Jev + routing/clustering/tagging/embedding in Wave 2, two-layer object graph & 4-stroke learned ontology across 3 waves, Choir Desk app replacement)

This document records the ratified desk-network architecture for Autopaper and
Autoputer, superseding bespoke per-desk state shapes and pre-K27 direct
Capture-to-Texture routing descriptions.

## 1. Core invariants

1. **Every desk has the exact same 3-cast structure (`choir.three_cast.v1`):**
   Capture, persistent Subbeat Research (`research:subbeat:<slug>`, fallback
   `offbeats`), Story / Texture (`texture:<doc>`), persistent Beat
   (`beat:<slug>`), persistent Front (`front:front`), Management, and App desks
   all share one typed `ThreeCast` contract (`internal/types/threecast.go`):
   - **Pastcast** — How did we get here? Compressed multi-scale context,
     competing accounts, what evidence changed prior belief, and pinned prior
     revision refs.
   - **Nowcast** — What matters right now at `cutoff_at`? Current state, delta
     since prior revision, active disputes, and explicit omissions.
   - **Forecast** — Precommitted falsifiable claims (`horizon_hours`,
     `p ∈ [0.02, 0.98]`, optional `range_min`/`range_max`, independent
     settlement rule, explicit falsifier) bound to the exact `Pastcast` and
     `Nowcast` revision.
   - Stored as a structured field on existing Texture revisions / commitment
     records (zero new SQL DDL, atomically revision-pinned for replay).
2. **Each cast in the 3-cast is individually retrievable via REPL across desks:**
   Any desk holding the `desk.cast.read` grant may call
   `choir.ReadDeskCast(deskID, factor, revisionRef...)` where `factor` is
   strictly `"pastcast"`, `"nowcast"`, or `"forecast"`.
   - Returns ONLY the requested factor plus its exact metadata (`desk_id`,
     `scale`, `factor`, `cutoff_at`, `revision_ref`, `evidence_refs`,
     `dependencies`, `provenance_labels`).
   - Enforces strict IFC custody: owner-private casts never leak to public
     desks, and reading an untrusted desk propagates `world_untrusted` and its
     provenance labels into the caller's run.
3. **Four-stroke learning governs every desk update and cross-desk delegation:**
   `Forecast` (bound to exact Pastcast/Nowcast revision) → `Outcome`
   (independent settlement alongside self-score; the self-vs-external delta is
   the signal) → `Lesson` (updates Pastcast/Nowcast context without rewriting
   old credit) → `Trust` (scoped per desk, topic, and horizon).
4. **End-to-end newsroom flow (K27):**
   - **Scale 0 — Capture Desk (`capture_router` + System 1 / Jev today; learned Capture Desk in Wave 2):**
     Owns the intake/System 1 substrate — **System 1 models (Jev)**,
     embeddings / vector DB, event clustering, active-story matching, tagging,
     and deterministic corroboration routing. Batches as many closed-choice
     questions as possible into one Jev call per flush, and routes verified
     evidence (`action=investigate`) to persistent Subbeat Research desks
     (`research:subbeat:<slug>`, fallback `offbeats`). Never opens or feeds
     stories directly. System 1 (Jev) also serves bounded closed-choice
     probability distributions (`choir.System1`) to Research and Story desks,
     while System 2 RLM desks always decide.
   - **Scale 1 — Persistent Subbeat Research Desks (`research:subbeat:<slug>`):**
     Investigates web, corpus, and permitted peer Textures at exact revisions;
     maintains its `ThreeCast`; coordinates peer-to-peer via four-stroke
     `Cast`/`ReportPacket` (hop-depth 1, cap 3/host-round, no separate chat
     channel); returns sourced `new` / `existing` / `hold` recommendations to
     its scoped `research-host:<slug>` applier, which verifies live public
     captures, rebuilds `EvidencePacket`, verifies live non-archived story
     targets, and commits A6 host-constant `OriginSystem` Casts to Texture.
   - **Scale 2 — Story / Texture Desks (`texture:<doc>`):**
     Sole revision custodian; maintains its `ThreeCast` and declares real
     4-horizon `prominence_horizons` (`1h / 24h / 168h / 720h`, zero synthetic
     `0.5` defaults, revision-pinned prominence).
   - **Scale 3 — Persistent Beat RLM Desks (`beat:<slug>`):**
     Woken on successful story publication (`publishVersionWithRetry`);
     maintains its beat `ThreeCast`; nominates, updates, or withdraws stories
     with predictions to its immediate parent.
   - **Scale 4 — Persistent Front Page RLM Desk (`front:front`):**
     Strictly reader-isolated (zero clicks, plays, or subscriptions);
     reconciles cross-beat nominations, challenges omissions, maintains the
     global `ThreeCast`, materializes `beat-index:front`, and publishes an
     immutable Exact Texture version to Store B after checking the predecessor.
   - **Surfaces & Private Personalization:**
     Logged-out `choir.news` serves the current published Front Texture.
     Signed-in user computers compose personal editions and Autoradio queues
     locally using the shared Front baseline plus editable plain-text user
     preferences (no hidden dossiers, no reader feedback to Front).

## 2. Wave 2 — Capture as a Learning Desk (Owning System 1 / Jev)

Owner ruling (2026-12-30): Capture itself becomes a desk in Wave 2, with
**System 1 models (e.g., Jev)** as a core subsystem the Capture Desk manages.
Raw captures do **not** enter the Capture Desk's RLM model context. Instead,
the Capture Desk maintains its `ThreeCast` and owns the System 1 / intake
pipeline:
- **System 1 (Jev) closed-choice judges** (event clustering, active-story
  matching, tagging, and bounded probability queries),
- **Vector DB / embeddings & object-graph indexing**, and
- **Routing policy & thresholds** into Subbeat Research desks.

Capture updates those parameters, prompts, and calibration via the four-stroke
learning engine using settled downstream Research, Story, and Beat outcomes
(false splits, false merges, quiet-attach misses, subbeat misroutes, and Jev
calibration Brier scores) — never by reading raw capture text in its RLM loop.

## 3. Two-Layer Object Graph & Learned Ontology (3-Wave Plan)

Owner ruling (2026-12-30): improve the Autopaper object graph by separating
its fixed storage/custody kernel from a **learned semantic ontology** stored
as versioned graph data, governed by the four-stroke learning engine rather
than ad-hoc Go struct changes or SQL DDL.

### Layer Split
- **Layer 0 — Runtime Plumbing (quarantined out of the world graph):**
  Operational tape records (`inbox_command`, `lifecycle_command`, `source_ref`,
  `lease`, `run`) stay outside the semantic world graph and are compressed /
  retired under K23.
- **Layer 1 — Fixed Hypergraph Kernel (6 immutable primitives in Go, strict IFC):**
  1. `Entity` — people, organizations, places, desks, sources, ideas, carrying
     relational Trust and Do-Say dependability scores.
  2. `Event` — non-local hyperedge over entities and time spans with global
     content-addressed identity (G1).
  3. `Claim` — who stated what at cutoff citing captures, settled
     independently by world outcomes (G6).
  4. `Relation` — versioned, confidence-weighted edge pointing to an
     `OntologyConcept`.
  5. `ThreeCast` — `Pastcast / Nowcast / Forecast` pinned to an exact graph
     snapshot (`choir.three_cast.v1`).
  6. `OntologyConcept` — first-class versioned definition with
     `candidate -> active -> retired` lifecycle (generalizing the existing
     `choir.entity_review` / `choir.entity_stopword` prototype).
- **Layer 2 — Learned Semantic Ontology (data in `og_objects`):**
  Entity classes & coreference/alias rules, typed relation predicates
  (`regulates`, `supplies`, `contradicts`, `reprints`, `falsifies`), event
  frames & dynamic subbeat/beat taxonomy (splitting dense `offbeats` clusters
  and merging dead beats), and virtual hyperedges (`pgvector` + BM25).

### 4-Stroke Selection Law (Predictive Compression, Not Aesthetics)
An ontology distinction is real in Choir iff conditioning on it makes Nowcasts
sharper, Forecasts better calibrated, or Pastcasts more compressed than the
baseline without it:
1. **Propose + Forecast:** Capture Desk (seeing dense `offbeats` or Jev
   split/merge errors) or System 2 desks emit a candidate `OntologyConcept`
   paired with a falsifiable forecast of expected Brier, split/merge, or
   retrieval lift.
2. **Shadow Rollout via System 1 (Jev):** Capture Desk compiles candidate
   types and predicates into batched Jev closed-choice prompts and vector
   projections in shadow — cheap labeling with zero System 2 wakes on raw
   captures.
3. **Independent Settlement:** Scored against settled world outcomes across
   24h/168h forecast Brier delta, Capture false-split/merge drop, Research
   `choir.Search` precision@k / Pastcast compression, and `Claim -> Entity`
   Do-Say calibration (with self-vs-external delta).
4. **Trust, Promote, or Prune:** Winners promote `candidate -> active` across
   Jev and all desks; zero-lift or redundant concepts are merged or tombstoned
   (preserving replay) to prevent ontology bloat.

### Ratified 3-Wave Rollout (with Wave 4 open for data-driven follow-on)
- **Wave 1 (Active now):** Live 3-cast newsroom (`research:subbeat:*`,
  `texture:*`, `beat:*`, reader-isolated `front:front`), individual cross-desk
  `choir.ReadDeskCast`, pinned Store B Front Texture and beat
  category ordering, and K23 Paper disk shrink (`B2` + `Z1` + `Z2` + orphan
  `source_entity` retirement).
- **Wave 2 (Capture Learning Desk + World-Graph Seed):** Capture becomes a
  learning desk managing System 1 (Jev) + embeddings/clustering/tagging over
  aggregate outcomes (zero raw captures in Capture's RLM context); wire global
  `Event` export (G1) + first-class `Claim` & Do-Say attribution (G6); launch
  `OntologyConcept` shadow learning starting with dynamic subbeat splits from
  `offbeats` and entity/relation predicates.
- **Wave 3 (Unified Hypergraph Traversal):** Single REPL traversal combining
  explicit typed hyperedges, virtual `pgvector`/BM25 hyperedges, and
  relational Trust weights across all desks.

## 4. Choir Desk App Replacement Plan

The existing Choir Desk app (`mobile/AutoradioLab/choir-desk.*`,
`choir-desk-snapshot.json` frozen 2026-12-25 at `cac9ac0ed`, and the hardcoded
6-node graph in `internal/proxy/choir_desk_v4.go`) is out of date:
- Replace the hardcoded 6-node graph in `internal/proxy/choir_desk_v4.go` with
  a live projection of active desks, their latest `ThreeCast` factors, peer
  four-stroke arcs, per-desk calibration (including self-vs-external deltas),
  and Front's explicit omissions.
- Retire the static pre-K27 snapshot assumptions ("two independent outlets open
  a story") and build the replacement Choir Desk view in Exact 3
  (`mobile/Autoradio3`) coordinated with K26.

## Owner rulings of 2026-12-31

Every desk continuously writes a living published Exact Texture. The front
page is the current Front Texture. The same rule holds for world, technology
and other beats and their nested desks such as technology/ai and
technology/cybersecurity. Store B holds choir.publication and immutable
choir.publication_version revisions. Each choir.texture_doc.v2 uses
BlockTransclusion to pin public story and child desk versions. Children
nominate to their immediate parent. Only roots nominate to front:front,
which remains isolated from reader signals. /api/platform/publications/front
projects that ordered document. Legacy choir.front_edition is a read fallback
only until the first publication for a slug.

Programmatic retrieval combines BM25 keywords, object-graph clustering and
vector DB neighbors before Jev receives its batched event_layer context.
The same three channels feed both the research:subbeat:<slug> digest and
Research REPL, with full-content story retrieval available to Research.
The [production counts](../problems/k27-ranking-duplicate-stories-and-zero-transclusion-2026-12-31.md)
are the baseline for the separate retrieval work.

### Publication and cutover

The Paper sends its decision through the existing authenticated commit path.
Corpusd resolves the pins against the Paper's public manifests, builds the
public document from those titles, and checks the live edges and policies
again under the graph write transaction. The local beat index keeps its
story excerpts. Public transclusions use the exact published titles.
The 4.1.0 vocabulary fits 36 blocks. Ranked stories take the first 30 slots
at most, then immediate children fill the remaining slots in slug order.
All published nested desks remain discoverable in the section list.

A canonical WorldMachine parent takes precedence. Otherwise use the host
section score when already available, then revision classification, then
public subject and story terms while scoring catches up. Unclassified
stories go to Offbeats. This last classification is heuristic and needs
comparison with live scores. The Technology route accepts both tech_ai and
technology. No historical duplicate is merged as part of this cutover.
