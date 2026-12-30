# Unified 3-Cast Desk Network Architecture (2026-12-30)

Standing: governing | kind: decided | settled-by: owner direction 2026-12-30 (unified 3-cast structure across every desk, individual REPL cast retrieval, Capture Desk owning & learning routing/clustering/tagging/embedding in Wave 2, Choir Desk app replacement)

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
     with predictions to Front.
   - **Scale 4 — Persistent Front Page RLM Desk (`front:front`):**
     Strictly reader-isolated (zero clicks, plays, or subscriptions);
     reconciles cross-beat nominations, challenges omissions, maintains the
     global `ThreeCast`, materializes `beat-index:front`, and exports an
     immutable predecessor-CAS `choir.front_edition` to Store B.
   - **Surfaces & Private Personalization:**
     Logged-out `choir.news` serves the exact committed `choir.front_edition`.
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

## 3. Choir Desk App Replacement Plan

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
