---
date: 2026-12-18
title: Autoradio Liquid Glass lens and top/bottom spacing polish
class: orange
---
What: Removed the double top safe-area inset inside Autoradio's full-bleed scrollers: `radio.contract`, `paper.contract`, `ui.contract` (`ToolScroll`, `PageScroll`) and `reader.contract` now pad their inner column with `calc(var(--exact-safe-area-inset-top, 0px) + 6px)` (and the Reader's revising offset is `66px` instead of `72px`), so the native scroller's own top clearance is not counted again by `env(safe-area-inset-top)`. `radio-statusbar-band` and the Reader's absolute revising overlay stay on `env(safe-area-inset-top)` outside the scroller. Tightened the floating bottom dock (`bar.contract` `bar-stack`) from `calc(env(safe-area-inset-bottom) + 6px)` to `max(10px, calc(env(safe-area-inset-bottom) - 20px))` (14pt on a home-indicator iPhone, 10pt floor); `BarClear` (`ui.contract`) drops from 150/214 to 124/188 and the `ctlClear` content-row frames (`members-content.contract`, `reader.contract`, `imported-docs.contract`, `queue.contract`) and viewer margins (`viewers.contract`) follow the same bottom clearance. Restored true native Liquid Glass on the lens and `Layer`: `backgroundMaterial` is `glass`/`glass-clear` (or `none` for style B), four-corner uniform radius is kept for `UIGlassEffect`'s `cornerConfiguration`, the lens wash opacity is exactly `th.lensWash` (0 for native glass), the heavy white frost gradient and inner white border strokes are removed, the lens keeps a subtle floating drop shadow, and `Layer` keeps its theme backing (`th.layerBacking`) under native glass for legible launcher rows.

Why: Owner review of Build `505491` (`55f86705a`) on iPhone found dead empty space below the Dynamic Island (the scroll's native content inset plus `env(safe-area-inset-top)` plus 12px), too much gap beneath the bottom glass lens, and a frosted blur look instead of crystal-clear native Liquid Glass. The old gray corner triangles came from top-only corner radii on `UIGlassEffect`, not from `glass` itself, so uniform corners keep native glass clean.

Proof: `EXACT2=... ALLOW_NO_MODELS=1 mobile/scripts/sync-exact-package.sh`, `bun exact.mjs contract build app.contract`, `bun test` in `mobile/AutoradioLab` (including new `glass-spacing.test.ts`), and `scripts/check-autoradio-native-boundary`; native device/simulator screenshots were not run in this builder lane.

Replaced: The double `env(safe-area-inset-top)` padding inside full-bleed scrollers, `calc(env(safe-area-inset-bottom) + 6px)` dock gap with oversized `BarClear`/`ctlClear`, and the frosted `ultra-thin`/`thin` lens and `Layer` with opaque paper washes, specular frost gradient, and heavy inner white strokes.

Undo: `git revert <sha>`.
