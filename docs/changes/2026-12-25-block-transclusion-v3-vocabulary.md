---
date: 2026-12-25
title: choir.texture_doc.v2 lock 3.0.0 adds the transclusion block
class: red
---
What: Added the `transclusion` typed editorial block (`BlockTransclusion`, `MaxTransclusions = 6`, `MaxTransclusionRunes = 1600`) to `choir.texture_doc.v2`, bumped `V2Version` from `2.1.0` to `3.0.0` (new lock `internal/texturedoc/lock/3.0.0.json`; historical locks untouched), wired validation, text projection (`"<quote>" — <caption> [n]` / `"<quote>" [n]`), and `CheckRefsKept` quote-preservation rules, added quotable block projection in `internal/texturewrite/publication_blocks.go`, added web reader support in `frontend/src/packages/texture/texture-v2.js` and `texture-v2.css` (escaped quote, citation marker, optional caption; fail-closed fallback on malformed blocks), and added matching Exact shapes (`TextureTransclusion`), parser/text projection (`texture-v2.ts`), and Rothko view (`TransclusionView` in `texture-block-views.contract`).

Why: Stage 2 of corpus-native story and podcast transclusion needs a first-class declarative block that older phones still read safely as plain text via `quote`/`caption` while web and newer phone readers draw it under the theme without any model-supplied look or URL fields.

Proof: Not proved live yet. Local tests: `internal/texturedoc/...`, `cmd/texturedoc-lock`, `internal/texturewrite`, `frontend/tests/texture-v2.test.mjs` (51/51), `mobile/AutoradioLab` (`texture-blocks.test.ts`, `texture-v2.test.ts`, `reader-parse.test.ts`, `contract-design-rules.test.ts`, `contract-typography-rules.test.ts` 154/154). RED review: Seat 1 DeepSeek PASS (`91eea8c32`); Seat 2 Sonnet BLOCK (`e7cb07a96`, web reader B1), then re-review PASS (`4e25848d2`). Claim: `20261225T0452Z-block-transclusion-v3-lands-healthy`.

Replaced: None (additive block kind; `2.0.0.json` and `2.1.0.json` remain intact for replay).

Undo: Revert the commit. Historical locks and decoders are unchanged; no prompt or producer emits `transclusion` yet, though `choir.WriteV2` accepts it, and reverting after a `transclusion` revision is stored causes that revision to fail `ParseV2` until migrated or redacted.
