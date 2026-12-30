# Exact 3 Paper iOS Safari Jetsam OOM from per-coat SVG layers (2026-12-30)

Status: fixed in lane `k26-safari-gpu-oom-fix`, not yet deployed. Mutation
class: orange (Exact 3 shared `PaintedField`, Paper feed windowing, and Web
packaging CSS).

## Problem

Opening `https://choir.news/exact3/paper` on iPhone Safari crashes the WebContent
process repeatedly (`"A problem repeatedly occurred on
https://choir.news/exact3/paper"`).

## Evidence

Measured on live `https://choir.news/exact3/paper` at `390×844` with
`deviceScaleFactor: 3` (iPhone 3× Retina):

- `/api/platform/publications/front` returns 100 stories, and `app.contract`
  mounted all 100 Paper cards simultaneously (`paperScrollH: 22,978 px`).
- Each card mounted a `PaintedField` with 9 separate `<svg opacity=coat.alpha>`
  elements inside `field-contour` (938 `<svg>` elements, 834 opacity compositing
  layers = **4,681.3 MB** of 3× DPR backing store) plus 3 oversized 1.5× `<svg>`
  brush masks inside `field-strokes` (309 `<svg>` elements = **1,951.6 MB** at
  3× DPR).
- Total on one Paper tab: **1,238 `<svg>` elements = 6,585.7 MB (6.6 GB)** of
  3× Retina SVG backing store. iOS Safari Jetsam kills WebContent around
  1.2–1.5 GB, especially with Mesm WASM loaded alongside the page.

## Belief

This is a single-source Exact 3 substrate defect across Web, iOS, and Android,
compounded by eager full-feed mounting and covered-frame GPU layers:

1. Putting each Rothko contour coat in its own `<svg opacity=coat.alpha>` forces
   9–11 separate compositing layers and backing stores per painted card where
   one `<svg>` with pre-baked `rgba(...)` `<path>` fills produces the same
   layered pigment with zero per-coat compositing layers (and satisfies iOS UIKit
   and Android SVG compilers, which refuse dynamic `opacity`/`fill-opacity` on
   `<path>`).
2. Mounting 3 oversized `field-strokes` brush masks on every repeated
   `paper-row` card multiplies GPU backing store across the feed without
   meaningful visual gain over the 9-coat Rothko contour (while hero/chrome
   fields — `front-page`, `radio-onair-stage`, `radio-queue-card`,
   `simplex-launch`, `bar`, `launcher-layer`, `launcher-key-card`,
   `launcher-search`, dock tiles, and `sourcePaint` — keep full 3-layer brush
   strokes).
3. Eagerly mounting all 100 front-page stories at once multiplies DOM and SVG
   backing store 5× over what fits near the viewport. Progressive windowing
   (`paperLimit = 20`, expanding `+20` on `"More stories"`, resetting to `20` on
   section/edition/topic/cursor/Back-Forward feed changes, and auto-expanding to
   cover an anchored story when returning from Reader) bounds mounted cards
   without clipping card bleed.

## Fix

1. **Single-SVG `PaintedField` and `onair-bloom` (`theme-color.ts`, `app.ts`,
   `app.contract`, `theme-data.mjs`, `package-web.mjs`)**: Added shared
   `withAlpha(color, alpha)` in `mobile/AutoradioLab/theme-color.ts` to
   pre-bake each coat's `fill` and `bloomFill` as `rgba(...)` when `alpha < 1`,
   enumerated the finite coat fill sets (including scumble halo coats `0.1` and
   `0.12`) in `theme-data.mjs` (which `stage-app.sh` runs across Web, iOS, and
   Android), collapsed `PaintedField` and `onair-bloom` into a single `<svg
   testId="field-contour">` containing `<path>` coats with zero per-coat
   `<svg>` opacity layers, and omitted `field-strokes` on repeated `paper-row`
   cards. Kept a dedicated `SourcePaintedField` for the single on-demand
   expanded inline citation card (`source-paint`, `body=theme.paper2`) so
   dynamic runtime `fieldPaint()` colors keep exact per-coat opacity on Web and
   a valid tinted card on native hosts.
2. **Progressive Paper windowing (`app.contract`)**: Added `paperLimit = 20`,
   auto-expansion to `max(paperLimit, paperAnchorIndex + 1)` when returning from
   Reader to an anchored story, `+20` expansion via `paper-more` (`"More
   stories"`), and clean resets of `paperLimit = 20` and `paperOrigin = ""` on
   section/edition/topic/reload/`olderStories` switches and browser Back/Forward
   Paper scope changes (`resetPaperOnScopeChange`).
3. **Covered-frame GPU release (`package-web.mjs`)**: Hid painted SVG fields on
   covered inert frames while Paper or Reader is active on mobile, and on inert
   Paper when Settings covers it, while keeping desktop sibling windows and live
   Settings preview of Radio intact.

Measured after fix on the 100-story `/paper` regression fixture at `390×844`
(`deviceScaleFactor: 3`): active `<svg>` count dropped from **1,238 → 32**
(64 total DOM including covered inert Radio), per-coat `<svg>` opacity layers
inside `field-contour` dropped from **834 → 0**, and total 3× DPR SVG backing
store across the page dropped from **6,585.7 MB → 168.4 MB** (-97.4%).

## Remaining

- Physical iPhone Safari soak test after deploy to staging (`choir.news/exact3/paper`)
  covering full scrolling, multiple `"More stories"` expansions, Reader round
  trips, and concurrent Mesm WASM audio playback.
