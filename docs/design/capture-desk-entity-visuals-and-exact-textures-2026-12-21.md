# Capture Desk, Entity-Bound Visuals, and Exact Texture Composition — Audit & Redesign (2026-12-21)

Standing: governing | kind: decided | settled-by: owner rulings 2026-12-21 ratifying programmatic entity visual lookups ahead of research + research REPL exposure (with arbitrary Wikipedia/Wikimedia queries), superseding legacy management_task backlog once Capture Desk cutover proves out on d@e, and hero-only front-page thumbnail promotion (tentative lean) | note: reconciles the 2026-11-23 first design, the 2026-12-10/16 world-machine spec, and the 2026-12-21 Exact Texture and image rulings against what actually runs on `origin/main` (`bc71fd849`).

Class: green (design doc). Rollback: revert. Written 2026-12-21 from `origin/main` (`bc71fd849`) after a direct code audit of `internal/agentcore/`, `internal/worldmachine/`, and `internal/platform/`.

Read alongside [World Machine Spec (2026-12-10, ratified 2026-12-16)](world-machine-spec-2026-12-10.md), [Universal Texture-as-Agent-Context & Yaegi–Exact Bridge](universal-texture-agent-context-and-exact-bridge-2026-12-21.md), [Textures ARE Exact & Yaegi RLM Audit](textures-are-exact-and-yaegi-rlm-audit-2026-12-20.md), [Five Days and Where We Stand](../reports/five-days-and-where-we-stand-2026-11-23.md), and [Management Task Queue Backlog](../problems/management-task-queue-backlog-2026-12-20.md).

---

## 1. Why This Redesign Now (Owner Direction, 2026-12-21)

Two live observations on 2026-12-21 exposed a single shared architectural gap:

1. **The paper's management queue is still growing despite K19 `T0` (`slots` 4→8):** live Node B paper-VM traces (`10:32`–`11:44 UTC`) showed `queued` climbing `2,945 → 2,986` (`oldest_age_s = 270,616s` = 3.13 days) while SQLite `write_pool` mean wait jumped 13× (`62ms → 832ms`). Raising slots only amplified contention in the **legacy per-capture `management_task` queue** that the Corpus Capture Desk was supposed to retire.
2. **Out-of-band AI illustrations on Autopaper stories are the wrong visual architecture:**
   > "So, now front page stories have ai-generated images. I don’t like that. Instead, images (from Wikipedia etc) should be researched by research desk; and texture agent includes them, with other visuals it creates (eg charts, graphs, motion, interactivity) in the texture exact code... Note, for the management queue, we have a long planned architectural fix. Review our docs for discussion of the corpus capture desk. Maybe we need to redesign this again in light of our exact texture redesign and image system. We should be capturing entities and that implies associated pictures (from Wikimedia etc) too." — owner, 2026-12-21

Before authoring new machinery, we audited every adjacent piece already in the codebase. **Most of the planned substrate is half-built, running in shadow, or built with zero production callers.**

---

## 2. Code-Verified Audit: What Is Built, Unwired, or Shadowed (`origin/main` at `bc71fd849`)

| # | Planned Capability | Actual Code State Today | File Anchors | What Stops It From Working Live |
| --- | --- | --- | --- | --- |
| **1** | **Capture Desk local-region compression (K9 WM4)** | **Built & running in shadow** | `internal/agentcore/wm_capture.go` (1,042 lines), `internal/worldmachine/capture.go` | Runs on every source poll into guest SQLite `choir.wm_*` (extracting up to 12 `entitytext` mentions + collisions + `ScoreTextureVsCapture`), **but nothing routes captures from it**. Meanwhile `internal/agentcore/capture_arrival.go:108` (`withIntakeTask`) still mints a legacy `choir.management_task` per poll — causing the 2,986-task backlog and `write_pool` stall. |
| **2** | **Canonical Entities & Capture-level `mentions_entity` / `in_event` edges** | **Split across two disconnected stores** | `internal/platform/publication_story_entities.go` (`choir.entity` with `WikidataID` `wd:Q<n>`), `internal/platform/capture_ready.go:811`, `internal/platform/graph_events.go` | `corpusd`'s `capture_ready` tries to read `mentions_entity` and `in_event` edges starting from captures, **but nothing writes `mentions_entity` on captures in Store B**. `publication_story_entities.go` only exports `choir.entity` + `mentions_entity` *after* a story publishes (`choir.Relate`). Meanwhile `wm_capture.go` writes `choir.wm_entity` into guest SQLite — disconnected from Store B `choir.entity` and `image_corpus_items`. |
| **3** | **Sparse Adaptive Beats & Surprise Routing (K9 WM5 / K15)** | **Built, ZERO production callers** | `internal/agentcore/wm_newsroom.go:388` (`CastNewsroomSurprises`), `:408` (`DetectAndPromoteEmergentBeats`), `internal/worldmachine/newsroom.go`, `beatgraph.go` | Only `RunNewsroomBeatLifecycleSweep` is wired (`wm_horizon_sweep.go:531`). Because nothing calls `CastNewsroomSurprises` or `DetectAndPromoteEmergentBeats` on live arrivals/wakes, **live beats stay at 0**. |
| **4** | **Multi-Horizon Prominence Forecasts (K9 WM6)** | **Read/rank path built, 0 live writers** | `internal/worldmachine/prominence.go`, `internal/frontimportance/scorer.go`, `internal/frontrank/rank.go` | Subjective 1–10 importance was retired and `frontrank` / `api_autoradio_paper` already consume prominence — but no live story wake writes prominence forecasts into `scores.json`, so ranking falls back to recency. |
| **5** | **Choir Self-Citation & Transclusion (`relies_on`)** | **Store + related-story ranker built, ~0 live writes** | `internal/objectgraph/reliance.go`, `internal/platform/publication_related.go:87` | `cited`/`cited_by` ranking works on `relies_on` edges, yet live stories almost never cite or transclude prior Choir stories or forecasts (`1` `relies_on` edge vs `500k+` `cites_capture`). |
| **6** | **Rights-Clean Image Corpus & Entity Visuals** | **Generic table built, wired to the wrong trigger** | `internal/platform/image_corpus_schema.go` (`image_attachments(subject_kind, subject_id)`), `internal/platform/image_source_wikimedia.go` | `image_attachments` is already polymorphic (`subject_kind`, `subject_id`) — not locked to `publication_version` — and `choir.entity` already carries `WikidataID` (`wd:Q<n>`). Yet `corpusd` wired it to out-of-band AI generation per published story instead of attaching researched Wikimedia/Wikidata/institutional media to **entities** and **research reports**. |
| **7** | **Typed Exact Textures (`choir.texture_doc.v2`, K19 T3–T4)** | **Schema, lock, phone & web renderers LIVE (`ddb5f04ed`); 0 live producers** | `internal/texturedoc/v2*.go`, `mobile/AutoradioLab/texture-block-views.contract`, `frontend/src/packages/texture/texture-v2.js` | Both readers render all 9 typed blocks (`para`, `claims`, `matrix`, `timeline`, `scenario`, `clip`, `figure`, `changed`, `frame`), with `figure` currently drawing a flat plate because no Texture producer attaches verified `image_corpus` IDs or emits v2 yet (waiting on K19 `T5`). |
| **8** | **Forecasts-as-Subscriptions & Debounced Warm Wakes** | **Specified in 2026-11-23 & 2026-12-10; not wired as the router** | `world-machine-spec-2026-12-10.md` §3 | Stories still wake via per-poll `management_task` Feed/Open loops instead of hot-path capture matching against waiting predictions and novelty/surprise thresholds. |

### Key Takeaway From the Audit
**We do not need a fourth parallel architecture.** Almost every building block already exists in `internal/worldmachine/`, `internal/platform/`, `internal/agentcore/`, and `internal/texturedoc/`. The failure mode is **split-brain wiring**:
- `wm_capture` writes to guest SQLite while `corpusd` reads Store B `choir.entity` and `mentions_entity`.
- `capture_arrival.go` keeps feeding the legacy `management_task` queue instead of routing through the Capture Desk.
- `CastNewsroomSurprises` and `DetectAndPromoteEmergentBeats` sit uncalled.
- `image_corpus` was bolted onto `publication_version` via AI generation instead of feeding **Entity** and **Research** visual evidence to **Exact Texture** agents.

---

## 3. Unified Redesign: Capture Desk + Entity Visuals + Texture-Directed Exact Composition

### 3.1 Core Data & Control Flow (One Pipeline, Retiring Legacy `management_task`)

```
[Source Poll / RSS / Telegram / Email / Social / Podcast]
        │
        ▼
(1) HOT PATH — Host `arrive` (zero LLM session per capture)
    • Fetch, clean, store capture body + 256-dim embedding in Store B (`corpusd`).
    • Extract candidate entities (`entitytext` + existing `choir.entity` alias/Wikidata index + nearest-capture entities).
    • Write `source` + `mentions_entity(capture -> choir.entity)` in Store B (closing Gap #2!).
        │
        ▼
(2) CAPTURE DESK — Compressed Local-Region Router (replaces per-capture `management_task`)
    • Batched per poll/window (one System-1 / fast-RLM stroke per batch, NOT one full RLM session per capture).
    • Receives each capture's **local region**: canonical `choir.entity` nodes (including their known aliases, Wikidata IDs, and attached visual assets), active story/beat nowcasts, open forecasts (subscriptions), and nearest captures.
    • Emits structured graph updates (4-stroke bundled):
        1. `attach` / `backs(event, source)` to existing story/beat/offbeat or cluster unmatched multi-outlet arrivals.
        2. Confirm/refine canonical `choir.entity` links (disambiguating `wd:Q<n>` vs `ent:<hex>`).
        3. Record collision surprise / forecast match against waiting subscriptions.
        4. Queue **entity visual enrichment** ONLY for newly minted or visually-bare canonical entities with high mention velocity.
    • **Wake rule:** Story and beat RLMs wake *debounced* ONLY on forecast hits, high-surprise collisions, or multi-outlet offbeat clusters — retiring `withIntakeTask` per-poll `management_task` creation!
    • **Scoring:** When a Texture desk later reads raw capture text, `ScoreTextureVsCapture` (already built in `wm_capture.go`!) scores the Capture Desk's compression so calibrated trust grows compression without ever removing Texture's raw-source audit floor.
        │
        ├──────────────────────────────────────────────────────┐
        ▼                                                      ▼
(3) ENTITY & EVENT VISUAL RESEARCH (Research Desk)     (4) BEAT / STORY TEXTURE RLM (Warm Path)
    • **Entity visual lookup (once per entity,             • Wakes on forecast hit / surprise / cast.
      reused across all stories):**                        • Context includes:
      - If entity has `WikidataID` (`wd:Q<n>`),              - Local-region captures + compressed collisions
        query Wikidata P18 (image) / P154 (logo) /           - Canonical entities + their **verified real images**
        P242 (map) → Wikimedia Commons file with               (`image_id`, `rights`, `attribution`, `license`)
        strict CC0/CC-BY/BY-SA/PD filter                     - Research Reports (including event-specific real
        (`image_source_wikimedia.go`).                         photos / institutional diagrams / primary data)
      - Fall back to approved institutional PD               - Retrievable Choir stories & forecasts (`relies_on`)
        sources (NASA/NOAA/US gov/LOC) or verified         • **Authors a `choir.texture_doc.v2` / Exact Texture:**
        Wikipedia lead media.                                - Places researched real images explicitly via
      - Register into `image_corpus_items` and                 `BlockFigure` (`image_id` + caption + alt + ref).
        attach to `image_attachments` with                   - Authors **code-driven visuals** in Exact:
        `subject_kind = 'entity'`,                             charts, timelines, comparison matrices, interactive
        `subject_id = entity.CanonicalID`.                     `scenario` models, motion, and typography.
    • **Event-specific visual research:**                    - Uses clean broadsheet typography with **zero forced
      - When a Texture casts to Research for a                 image** when no real photo or chart earns space.
        named story gap, Research may return                 - Emits multi-horizon prominence forecasts (Gap #4)
        verified rights-permitted event photos                 and `relies_on` transclusions (Gap #5).
        (`subject_kind = 'capture'` or `'research'`).      • **NO out-of-band AI illustration generator** runs on
                                                             Autopaper news stories.
```

### 3.2 How Downstream Surfaces Consume Texture-Directed Visuals
- **`choir.news` Autopaper Front Page & Public Landing:** Shows a story's lead visual ONLY when the Texture itself explicitly includes a verified visual (`BlockFigure` referencing a rights-permitted `image_id` in `image_corpus_items`, or a Texture-authored Exact chart/visual card). Stories with pure reporting render as crisp typographic broadsheet entries — never generic AI art.
- **`choir.news` & Autoradio Reader (`K19 T4`):** Upgrade `BlockFigure` (`texture-block-views.contract` & `texture-v2.js`) to resolve verified `image_id`s directly via `/api/platform/images/<image_id>/web` with mandatory attribution/license caption, while preserving the flat placeholder fallback if an image is absent or tombstoned.
- **Autoradio Visual Stage (Simplest Computational Cinematography, `db46fdf43`):** Paces over the verified real photos and Exact visual cards declared by the backing story Textures (plus entity portraits/maps for the story's central entities when declared by the Texture), never side-car AI illustrations.
- **24/7 Broadcast Producer RLM (January track):** Uses the exact same Entity + Story verified visual assets and Exact chart pattern Textures as constitutive elements inside a 1080p30 Exact scene.

### 3.3 Doctrine & Operating-Contract Invariants Preserved
- **One custodian per kind:** `corpusd` remains custodian of Store B `choir.entity`, `mentions_entity`, `image_corpus_items`, and `image_attachments`; each story Texture remains sole writer of its own `choir.texture_doc.v2` revisions and visual layout; Research remains read-only world-evidence authority (never writing stories).
- **No switches, no invented rate limits:** Retiring `withIntakeTask` happens by cutover once Capture Desk shadow parity passes — not behind a permanent toggle. Wikimedia/Wikidata fetches follow observed provider backoff (`learned pacer`), never arbitrary caps.
- **Rights discipline:** Only verified `cc0`, `cc-by`, `source-licensed`, or `owner-uploaded` media (strict license normalization + attribution + license URL) attach to `entity` or `publication_version` news visuals. AI image/video generation remains strictly opt-in for explicit creative/studio/broadcast constitutive requests, never automatic on news stories.
- **Crash safety (Law L6):** In-memory hot-path queues drop cleanly on crash; committed `choir.entity`, `mentions_entity`, `backs`, and `image_attachments` are idempotent and durable on the tape / Store B.

---

## 4. Proposed Cutover Sequence (Wiring Existing Code Before Writing New Code)

Ordered strictly by **wiring what already exists first** and **killing the legacy backlog at its root**:

1. **Slice 0 (IN FLIGHT NOW, 2026-12-21):** Stop out-of-band AI illustrations on Autopaper stories (non-destructive filter on `publication_version` reads + disable auto AI backfill/publish generation) and add recency weighting to `AskPublished` & `choir.news` custom editions.
2. **Slice 1 — Wire Unwired K9/K15 Newsroom & Entity Bridges (Low-code, high-payoff):**
   - Wire `CastNewsroomSurprises` and `DetectAndPromoteEmergentBeats` (`wm_newsroom.go:388,408`) into the capture/horizon loop on `d@e` first, then staging, so live beats move from `0` to non-zero.
   - Bridge `wm_capture.go` extracted entities to Store B `choir.entity` + `mentions_entity(capture -> entity)` so `capture_ready.go:811` has live edges and `state.db` stops duplicating entity state.
   - Wire multi-horizon prominence forecast writes from Texture wakes into `scores.json` (closing Gap #4).
3. **Slice 2 — Entity Visual Enrichment (`subject_kind = 'entity'`) + `BlockFigure` Image Rendering:**
   - Add Wikidata `P18`/`P154`/`P242` → Wikimedia Commons verified lookup in `internal/platform/` (reusing `image_source_wikimedia.go`'s hardened license filter), attaching verified real images to `image_attachments(subject_kind='entity', subject_id=<entity_canonical_id>)`.
   - Expose entity-attached visuals in the Texture local-region context and upgrade `BlockFigure` in `texture-block-views.contract` + `texture-v2.js` to render verified `image_id`s from `/api/platform/images/<id>/web` with attribution.
4. **Slice 3 — Capture Desk Cutover & Retirement of Legacy `management_task` Queue (RED, 2 review seats):**
   - Promote the Capture Desk (`wm_capture.go` + batched System-1 local-region router) from shadow to active router: `attach` / `backs` + subscription wake triggers replace `capture_arrival.go:108`'s `withIntakeTask`.
   - Measure live paper-VM `queued`, `write_pool` wait_ms, and capture-to-publish latency on staging before deleting legacy per-capture `management_task` code.
5. **Slice 4 — K19 `T5` (`beat.spawn`) + Texture-Directed Exact Visuals (RED, 2 review seats):**
   - Enable the first live `choir.texture_doc.v2` Texture producer (`T5` beat + story Texture) that explicitly places entity/research `BlockFigure` images alongside code-authored Exact `claims`, `matrix`, `timeline`, `scenario`, and chart visuals, plus `relies_on` Choir self-citations.

---

## 5. Ratified Decisions (Owner, 2026-12-21)

1. **Programmatic entity visual lookup before Research Desk + Research REPL exposure (settled):**
   - *"Yes we should do programmatic lookups before research desk. Those all should be available in research desk repl in addition to full arbitrary Wikipedia queries."*
   - Canonical entities get programmatic Wikidata (`P18`/`P154`/`P242`) / Wikimedia Commons rights-filtered visual lookup ahead of the Research Desk (zero LLM/paid cost, attaching to `image_attachments(subject_kind='entity', subject_id=entity.CanonicalID)`).
   - Those same programmatic lookup helpers are **also** exposed directly inside the Research Desk Yaegi REPL alongside arbitrary Wikipedia/Wikimedia query tools, so Research can inspect, refine, or search event-specific photography directly during a story research turn.
2. **Legacy `management_task` backlog (`2,986` queued rows) (settled):**
   - *"Yes, mark old tasks superseded."*
   - Once Slice 3's Capture Desk cutover is proved live on `d@e`, mark the old queued `management_task` rows `superseded` on the tape (reversible, per K19 D3) so the paper VM's `write_pool` clears cleanly instead of draining for days.
3. **Lead image promotion on the Front Page (tentative lean — `hero` only):**
   - *"Promote hero only I think (not sure)"*
   - Default to promoting a Texture's `BlockFigure` to the Front Page card thumbnail only when explicitly marked `hero: true` by the Texture agent (preventing small inline diagrams/charts from becoming awkward hero crops; easy to revisit after seeing real Texture-authored editions).
