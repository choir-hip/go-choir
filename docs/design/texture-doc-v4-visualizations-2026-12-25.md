# `choir.texture_doc.v4`: Declarative Visualizations (`chart`, `graph`, `scene`), `StateAt`, and Choir Desk Conversion (2026-12-25)

Standing: governing | kind: wanted | settled-by: owner ruling of 2026-12-25

Class: green (design specification). Rollback: revert.

Owner ruling (2026-12-25):
> Visualizations for Choir Desk are to be done as `choir.texture_doc.v4` (the chart/graph/scene/interactive visualization block family — not lock `3.0.0`, which is already taken by `BlockTransclusion`). Choir Desk conversion to Exact Textures v4 visualizations is KEY and is the evaluation for Exact Textures working.

This document supersedes the `3.0.0` version label in Roadmap W3 of [choir-desk-rlm-api-v0-2026-12-22.md](choir-desk-rlm-api-v0-2026-12-22.md) and defines the exact schema, pure evaluator, renderer surface, Choir Desk custody conversion, review process, and end-to-end acceptance proof.

---

## 1. Schema Identity & Lock Immutability

- **Schema ID:** `SchemaV4 = "choir.texture_doc.v4"`.
- **Vocabulary lock:** `V4Version = "4.0.0"`, locked at `internal/texturedoc/lock/4.0.0.json` via `cmd/texturedoc-lock`.
- **Historical immutability:** `internal/texturedoc/lock/2.0.0.json`, `2.1.0.json`, and `3.0.0.json` (`BlockTransclusion`, landed in `bebdbc0a6`) are never modified. All v1, `choir.texture_doc.v2` (`2.0.0`/`2.1.0`), and `3.0.0` (`BlockTransclusion`) decoders, projections, and readers remain live for historical revisions and pinned transclusions.
- **Additive block family:** `choir.texture_doc.v4` keeps the full v1 prose subset and all ten `3.0.0` typed editorial blocks (`para`, `claims`, `matrix`, `timeline`, `scenario`, `clip`, `figure`, `changed`, `frame`, `transclusion`) and adds three visualization block kinds: `chart`, `graph`, and `scene`.
- **Strict data-only boundary:** Zero color hex values, fonts, CSS, HTML/SVG markup, JavaScript, script handlers, or raw URLs in any v4 block field. Decoders reject unknown keys and mismatched casing. Themes (Exact / Rothko) own every visual token.

---

## 2. Declarative Block Schemas & Strict Bounds

Every visualization block carries `id`, `type`, `caption` (plain text, bounded), and required non-empty `derived_from: []Ref` pointing to verified source entities (never unattributed synthetic numbers). All numeric values must be finite (`!NaN && !Inf`).

### 2.1 `chart` (`type: "chart"`)

Visualizes time-series, categorical, or numeric distributions backed by cited sources or `choir.dataset` / `choir.public_dataset` records.

| Field | Type / Rule | Bounds |
| --- | --- | --- |
| `id` | string, unique block id | non-empty |
| `kind` | enum: `"line" \| "bar" \| "area" \| "scatter"` | closed enum |
| `caption` | string (plain text) | <= 240 runes |
| `x_label`, `y_label` | string (plain text, optional) | <= 80 runes each |
| `y_unit` | string (plain text, optional) | <= 32 runes |
| `series` | `[]ChartSeries` | 1..8 series |
| `annotations` | `[]ChartAnnotation` (optional) | 0..12 |
| `derived_from` | `[]Ref` | >= 1 ref |

- **`ChartSeries`:** `id` (unique within block), `label` (<= 80 runes), `tone` (closed semantic enum: `"primary" | "secondary" | "ok" | "warn" | "bad" | "neutral"`), `points` (`1..120` points), optional `ref`.
- **`ChartPoint`:** `x` (finite number or ISO-8601 date/UTC string matching series axis mode), `y` (finite number), optional `label` (<= 80 runes), optional `ref`.
- **`ChartAnnotation`:** `id`, `x`, `label` (<= 120 runes), `tone` (same closed enum), optional `ref`.

### 2.2 `graph` (`type: "graph"`)

Visualizes directed/hierarchical/flow relationships (such as Choir's pipeline, campaign dependency DAG, or citation graph).

| Field | Type / Rule | Bounds |
| --- | --- | --- |
| `id` | string, unique block id | non-empty |
| `layout` | enum: `"dag" \| "hierarchy" \| "radial" \| "flow"` | closed enum |
| `caption` | string (plain text) | <= 240 runes |
| `nodes` | `[]GraphNode` | 1..64 nodes |
| `edges` | `[]GraphEdge` | 0..128 edges |
| `derived_from` | `[]Ref` | >= 1 ref |

- **`GraphNode`:** `id` (unique within block), `label` (<= 80 runes), `group` (optional, <= 40 runes), `status` (closed semantic enum: `"ok" | "warn" | "bad" | "pending" | "neutral"`), `detail` (optional, <= 240 runes), optional `ref`, optional `target_block_id`.
- **`GraphEdge`:** `from` (must exist in `nodes`), `to` (must exist in `nodes`), `label` (optional, <= 60 runes), `kind` (closed enum: `"flows" | "depends" | "cites" | "owns" | "measures"`), optional `weight` (finite >= 0).
- **Validator invariants:** Referential integrity on every edge (`from`/`to` resolve to declared nodes); `layout == "dag"` rejects directed cycles; no orphan duplicate node IDs.

### 2.3 `scene` (`type: "scene"`)

Coordinates interactive stepping, playback narration, and frame-addressed inspection across blocks, graph nodes, chart points, and scenario parameters inside the same document.

| Field | Type / Rule | Bounds |
| --- | --- | --- |
| `id` | string, unique block id | non-empty |
| `caption` | string (plain text) | <= 240 runes |
| `fps` | int | 1..60 |
| `duration_frames` | int | 1..18000 |
| `cues` | `[]SceneCue` | 1..64 cues, strictly sorted by `start_frame` |
| `derived_from` | `[]Ref` | >= 1 ref |

- **`SceneCue`:**
  - `id` (unique within scene)
  - `start_frame`, `end_frame` (`0 <= start_frame < end_frame <= duration_frames`)
  - `target_block_id` (must resolve to an existing block in the same document, excluding self-reference)
  - `focus_ids` (optional list of node/series/annotation IDs within `target_block_id`, <= 16)
  - `param_overrides` (optional finite numeric overrides keyed by scenario param name when `target_block_id` is a `scenario`, validated against `[min, max]`)
  - `spoken_text` (plain text narration for Autoradio/TTS, <= 400 runes)
  - `refs` (optional `[]Ref`)
- **Validator invariants:** No self-referencing `target_block_id`; non-overlapping cue ordering (or well-defined latest-starting active cue rule in `StateAt`); all scenario overrides stay strictly inside declared `[min, max]`.

---

## 3. Pure Deterministic `StateAt(resolvedScene, frame)`

One pure, clock-free, allocation-bounded function drives interactive web stepping, Exact mobile/web playback, Autoradio narration cues, and future headless MP4/48 kHz broadcast rendering:

- **Signature:**
  - Go: `texturedoc.StateAt(scene ResolvedScene, frame int) SceneFrameState` (`internal/texturedoc/v4_state.go`)
  - Exact TS: `stateAt(scene, frame)` (`mobile/AutoradioLab/texture-v4-state.ts`)
  - Web JS: `stateAt(scene, frame)` (`frontend/src/packages/texture/texture-v4-state.js`)
- **Semantics:**
  - Clamps `frame` to `[0, duration_frames]`.
  - Finds active cue where `start_frame <= frame < end_frame` (at `frame == duration_frames`, selects the final cue with `progress = 1.0`).
  - Computes `progress = (frame - cue.start_frame) / (cue.end_frame - cue.start_frame)` in `[0, 1]`.
  - Returns `{ frame, clampedFrame, activeCueId, targetBlockId, focusIds, paramValues, spokenText, progress }`.
  - When a `frame` falls inside a gap between cues, returns `{ activeCueId: "", targetBlockId: "", focusIds: [], paramValues: {}, spokenText: "", progress: 0 }`.
- **Cross-runtime parity lock:** Shared golden fixture `mobile/fixtures/texture-v2/v4-state-eval.json` verified by `go test ./internal/texturedoc`, `bun test` in `mobile/AutoradioLab`, and `node --test` in `frontend/tests`.

---

## 4. Public View, Speech Projection, Diff & Transclusion

- **`PublicViewV4`:** Preserves D1 (`claims` rows keep `supported` only). Strips any `chart`/`graph`/`scene` annotation or cue whose sole `refs` point to a hidden/non-public claim row, and strips `changed` references to hidden block IDs. Never emits owner-private diagnostics in public-tier Choir Desk Textures.
- **Reading-order speech/text projection (`ProjectV4`):**
  - `chart`: caption, axis labels/units, each series summary (first, min, max, last finite point + unit), annotations in order.
  - `graph`: caption, layout description, nodes in topological/declaration order with status, directed edge summary ("A flows to B").
  - `scene`: caption, total duration (`duration_frames / fps` seconds), each cue's `spoken_text` in frame order.
  - Result feeds `content` / `doc.plain` and Autoradio speech directly — a listener hears the same facts as a reader.
- **`ComputeChanged`:** Tracks `chart`, `graph`, and `scene` IDs (plus cue/series/node changes inside `idContents`) as added, reworded, or retired.
- **`BlockTransclusion` pinning:** A parent story/Texture may transclude a specific `chart`, `graph`, or `scene` block by `(source_texture_id, version/revision, block_id)`. Revising the source Texture creates a new revision without altering previously pinned transclusions.
- **Layout integration:** Per [texture-typography-columns-and-rothko-transclusion-2026-12-23.md](texture-typography-columns-and-rothko-transclusion-2026-12-23.md), `chart`, `graph`, and `scene` blocks always occupy full-width span bands (`band.kind == "span"`) between multi-column text flows.

---

## 5. Exact Shared Contracts & Web Renderer Parity Surface

| Layer | Files | Responsibility |
| --- | --- | --- |
| Go schema/lock/eval | `internal/texturedoc/{v4.go,v4_validate.go,v4_state.go,v4_project.go,v4_spec.go}`, `lock/4.0.0.json`, `mobile/fixtures/texture-v2/v4-state-eval.json` | Canonical types, validation, `PublicViewV4`, `ProjectV4`, `StateAt`, lock |
| Custody/write/platform | `internal/texturewrite/`, `internal/platform/` | Validate & accept v4 revisions, public view projection, block-level transclusion |
| Web reader | `frontend/src/packages/texture/{texture-v2.js,texture-v4-state.js}` | Render escaped interactive SVG/HTML charts, graphs, and frame-stepped scenes under theme tokens (zero model HTML/CSS/URLs) |
| Exact shared contracts | `mobile/AutoradioLab/{texture-blocks.contract,texture-block-views.contract,texture-v2.ts,texture-v4-state.ts,reader-parse.ts,reader-bands.ts}` | Data shapes, pure `stateAt`, interactive views (focus node, scrub scene frame, inspect series point), full-width `span` bands |
| Choir Desk conversion | `mobile/AutoradioLab/{choir-desk.contract,choir-desk.ts}` + host Choir Desk custodian integration | Render live/campaign/architecture views from custodian-accepted v4 Textures instead of shipped snapshot/Markdown/HTML scraping |

**Coordination boundary with Exact Web / Rothko (`t3/halve-exact-web-bundle`, `c6c16e6ab`):** Zero edits to `desk-stage.contract`, `ground.contract`, `ground-types.contract`, `members-ground.contract`, `pages.contract`, or `ui.contract`. V4-1/V4-2 rebase onto `t3/halve-exact-web-bundle` once it lands so Choir Desk v4 runs on the unified single-`PageFrame` / slim `FieldGround` surface.

---

## 6. Choir Desk Custodian Conversion

Choir Desk is the evaluation proving Exact Textures work end to end:

1. **Source of truth:** Choir Desk produces versioned `choir.texture_doc.v4` Textures through Texture custody (custodian lease + validation + append-only revision history), covering:
   - **Campaign & Architecture Graph Texture** (`graph` DAG/flow of pipeline and mission stations + prose).
   - **Paper Health & Metrics Chart Texture** (`chart` series over measured health/throughput metrics + live/stale boundary).
   - **Interactive Briefing Scene Texture** (`scene` coordinating prose, chart series, graph nodes, and `spoken_text` cues for Listen/Autoradio).
2. **Tier separation preserved:** Public-tier Choir Desk Textures carry coarse public status and public release facts only (no owner diagnostics, commits, VM/computer IDs, alerts, or private operational records). Owner-tier diagnostics stay strictly behind owner auth.
3. **Read-only repository preview preserved:** Opening a repo doc previews it without mutating the source file on disk (K24 D1 default).
4. **No snapshot/Markdown/HTML scraping in the canonical path:** `scripts/choir-desk-snapshot.py` remains only as an offline transition/bootstrap helper until V4-2 replaces it as the canonical Choir Desk data path.

---

## 7. Staged Slices, Two-Seat RED Review & Rollback

| Slice | Scope | Class & Review | Depends On |
| --- | --- | --- | --- |
| **V4-0** | Design spec & doc alignment from `3.0.0` to `choir.texture_doc.v4` (this doc + 4 updated docs) | `green` (no model review) | — |
| **V4-1** | `internal/texturedoc` v4 schema/lock `4.0.0`/`StateAt`/golden fixture, custody/projection/transclusion wiring, Exact + web renderers | `red` — **two seats** (DeepSeek v4.1 Flash + Claude Sonnet 5.6) | V4-0 + `t3/halve-exact-web-bundle` |
| **V4-2** | Choir Desk RLM/custodian production of v4 Textures & UI cutover off snapshot/HTML/Markdown scraping (keeping public/owner fence) | `red` — **two seats** (DeepSeek v4.1 Flash + Claude Sonnet 5.6) | V4-1 |
| **V4-3** | End-to-end acceptance proof script on `d@e` + staging (`choir.news` & `/exact/`) | `yellow`/`green` proof receipt | V4-2 |

**Rollback:** Revert the affected slice commit (`V4-2` restores snapshot fallback cleanly; `V4-1` reverts new writers while keeping v1/v2/`3.0.0` decoders untouched). Never rewind the append-only tape or delete accepted revisions.

---

## 8. End-to-End Acceptance Proof (V4-3)

A rerunnable proof run against `d@e` and staging (`https://choir.news` + `/exact/`) passes only when ALL hold:
1. **Custodian write & refusal:** Choir Desk commits a v4 briefing Texture (`chart` + `graph` + `scene`) through Texture custody; a direct unleased write and a malformed v4 payload (unknown key, hex color, dangling edge, cyclic DAG, out-of-range scenario override, missing `derived_from`) are each refused without moving the revision head.
2. **Cross-runtime `StateAt` parity:** Go, Exact TS, and Web JS agree bit-for-bit on `mobile/fixtures/texture-v2/v4-state-eval.json`, and stepping the scene on `/exact/` and `choir.news` highlights the exact `target_block_id` and `focus_ids` for each frame.
3. **Interactive inspection:** Reader selects a graph node (sees status/detail), hovers/selects a chart point (sees value/unit/ref), and scrubs the scene without executing any model-supplied code or markup.
4. **Speech projection:** Autoradio / Listen reads `ProjectV4` output in reading order covering chart summaries, graph edges, and scene `spoken_text` cues — matching visual facts.
5. **Pinned transclusion across update:** A drill Autopaper story pins a specific v4 `graph` block at revision `r1`; revising the Choir Desk Texture to `r2` leaves the story resolving `r1`'s exact block, refs, and attribution while Choir Desk displays `r2`.
6. **Public/owner fence:** Signed-out fetch of public Choir Desk v4 Textures contains zero owner diagnostics, commits, VM/computer IDs, or non-`supported` claim rows.
7. **Historical compatibility & Paper health:** Existing v1, v2, and `3.0.0` (`BlockTransclusion`) publications still resolve cleanly; `scripts/check-live-paper-health` exits 0 post-deploy and post-minute-7 sweep with zero OOMs or alerts.
