---
date: 2026-12-25
title: choir.texture_doc.v4 core schema, lock 4.0.0, StateAt, and Exact + web renderers
class: red
---
What: Added Slice V4-1 of `choir.texture_doc.v4` (`SchemaV4`, lock `internal/texturedoc/lock/4.0.0.json` leaving `2.0.0`, `2.1.0`, and `3.0.0` untouched): strictly decoded `chart`, `graph`, and `scene` declarative visualization blocks with closed enums, bounds, DAG cycle rejection, cross-block reference/focus/scenario-override checks, pure deterministic `StateAt` (`internal/texturedoc/v4_state.go`, `frontend/src/packages/texture/texture-v4-state.js`, `mobile/AutoradioLab/texture-v4-state.ts`) locked by shared golden fixture `mobile/fixtures/texture-v2/v4-state-eval.json`, order-independent fixed-point `PublicViewV4` D1 filtering (removing non-`supported` claim rows, hidden-claim-only chart annotations and scene cues including mixed cue refs and cues without `focus_ids`, empty-`derived_from` charts, and hidden-only sources from `Chart.DerivedFrom`/`Scene.DerivedFrom`, clearing dangling graph targets, plus `CitedSourceEntityIDs`/`FilterSourceEntities`), `ProjectV4` speech/reading-order projection, `ComputeChanged`/`CheckNetAdd`/`CheckRefsKept` support, server-side D1 filtering and publishing for both `choir.texture_doc.v2` and `choir.texture_doc.v4` (`internal/platform/publication_structured.go`, filtering `body_doc` and `source_entities` then re-validating with `ValidateTyped`), custody/write/Yaegi/host beat-RLM v4 wiring (`internal/texturewrite/{publication_blocks,base,v2}.go`, `internal/yaegikernel/texture_v2.go`, `internal/agentcore/wm_beat_rlm.go`), theme-token-only interactive web renderers (`frontend/src/packages/texture/{texture-v2.js,texture-v2.css,App.svelte}`), and Exact shared contracts and interactive views with revision-keyed `rv4`/`rscn` resources and active-target/focus highlighting (`mobile/AutoradioLab/{texture-blocks.contract,texture-block-views.contract,texture-v2.ts,reader-parse.ts,members-reader.contract,app.contract,app.ts,reader.ts}`).

Why: Per owner ruling of 2026-12-25, Choir Desk visualizations belong in `choir.texture_doc.v4` (not `3.0.0`, already taken by `BlockTransclusion`) and serve as the core acceptance vehicle proving Exact Textures end to end.

Proof: Not proved live yet (pending two-seat RED review, CI, deploy, and Slice V4-2/V4-3). Local verification recorded in the Slice V4-1 handoff report.

Replaced: None (additive schema `choir.texture_doc.v4`; v1, `choir.texture_doc.v2`, and `3.0.0` `BlockTransclusion` remain live and unchanged).

Undo: Revert the commit. Historical locks `2.0.0.json`, `2.1.0.json`, and `3.0.0.json` and existing decoders are unchanged; no production producer emits `choir.texture_doc.v4` yet.
