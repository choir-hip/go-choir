---
date: 2026-12-26
title: Natural aspect-ratio framing and editorial overlap for web v2/v4 texture figures
class: orange
---
What: Replaced the fixed `3/2` and `16/9` `object-fit: cover` crop in `frontend/src/packages/texture/texture-v2.css` with natural aspect-ratio `object-fit: contain` framing, `.v2-photo[hidden] { display: none }` so failed photos stay hidden under `display: block`, a `--choir-surface-document` top paper overlap veil under hero labels, and `display: none` plate hiding via `data-v2-loaded` on loaded figures in `frontend/src/packages/texture/texture-v2.js` (`hydrateTextureV2`), plus tightened unit tests in `frontend/tests/texture-v2.test.mjs`. `renderFigure` HTML output is unchanged.
Why: K25 web renderer parity with Exact Web/Rothko (`mobile/AutoradioLab/reader.contract`) per `docs/design/podcast-discourse-object-graph-2026-12-25.md` §4, so editorial photos render whole without cropping and SVG fallback plates do not peek past portrait images.
Proof: Not proved live on staging yet (pending review, CI, and deploy); local `node --test frontend/tests/texture-v2.test.mjs` and `npm run build` in `frontend/` verify CSS rules, `load`/`error`/already-complete photo hydration, and frontend build checks.
Replaced: Fixed `aspect-ratio: 3 / 2`, `aspect-ratio: 16 / 9`, and `object-fit: cover` cropping on `.v2-photo-frame .v2-plate` and `.v2-photo`.
Undo: Revert the commit.
