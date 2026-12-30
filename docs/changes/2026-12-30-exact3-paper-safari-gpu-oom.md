---
date: 2026-12-30
title: Fix Exact 3 Paper iOS Safari Jetsam OOM via single-SVG contours, progressive windowing, and covered-frame GPU release
class: orange
---

What: Added shared `withAlpha(color, alpha)` in `mobile/AutoradioLab/theme-color.ts`, collapsed `PaintedField` and `onair-bloom` in `mobile/Autoradio3/app.contract`, `app.ts`, and `theme-data.mjs` (staged across Web, iOS, and Android by `stage-app.sh`) from 9–11 separate `<svg opacity=coat.alpha>` elements into one `<svg testId="field-contour">` with pre-baked `rgba(...)` `<path>` fills (`fill` and `bloomFill`, including scumble halo coats `0.1`/`0.12`), retained `SourcePaintedField` (with `body=theme.paper2` fallback) solely for the single on-demand expanded citation card (`source-paint`) so dynamic `fieldPaint()` host colors preserve exact per-coat translucency on Web and tinted rendering on native, omitted the 3 oversized `field-strokes` brush masks on repeated `paper-row` cards (keeping full brush strokes on `front-page` lead and all hero/chrome surfaces), added progressive Paper windowing (`paperLimit = 20`, expanding `+20` on `"More stories"`, auto-expanding to cover anchored stories on Reader return, and resetting `paperLimit = 20` and `paperOrigin = ""` on section/edition/topic/reload/`olderStories` and browser Back/Forward scope changes), released painted SVG GPU layers on covered inert mobile frames in `package-web.mjs`, and recorded the problem in `docs/problems/exact3-paper-ios-safari-svg-oom-2026-12-30.md`.

Why: Live `https://choir.news/exact3/paper` on iPhone Safari (`390×844` @ 3× DPR) mounted all 100 front-page stories simultaneously with 1,238 `<svg>` elements and 834 per-coat opacity compositing layers totaling 6,585.7 MB of 3× Retina SVG backing store, repeatedly triggering iOS Safari WebContent Jetsam OOM crashes.

Proof: `bun test` in `mobile/Autoradio3` passes (193 pass, 0 fail); `check-mobile.sh` passes for `web`, `ios`, and `android`; Web Exact 3 build + package passes `regressions.mjs` (100-story `/paper` at `390×844` 3× DPR measured 32 active SVGs, 0 per-coat opacity SVG layers, 168.4 MB 3× DPR backing store — down from 1,238 SVGs / 834 opacity layers / 6,585.7 MB — plus verified 20 → 40 expansion, story #35 Reader anchor restore, section switch reset, `olderStories` cursor reset, and `source-paint` per-coat translucency), Chromium `theme-check.mjs`, and WebKit `theme-check.mjs`; `scripts/check-entries`, `scripts/check-doc-standing`, and `scripts/check-autoradio-native-boundary` pass. Live physical iPhone Safari soak remains to be verified after staging deploy.

Replaced: Multi-`<svg opacity=...>` `PaintedField` and `onair-bloom` markup, eager 100-card Paper mounting, and `paper-row` brush-mask strokes.

Undo: Revert this commit (`git revert <sha>`).
