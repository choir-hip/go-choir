---
date: 2026-12-30
title: Fix Exact 3 Web /exact-pkg/ scoping, shared Rothko CSSOM, desktop GPU layer release, Ask heights and Mesm WASM cancellation
class: orange
---

What: Fixed four confirmed Exact 3 Web crash, hang, and memory defects:
(1) Added `'exact-pkg/'` to `scopedHTML` rewriting and `verifyScope` in
`mobile/Autoradio3/package-web.mjs` (plus `theme-check.mjs` asset-escape guard
and unit tests in `mobile/Autoradio3/package-web.test.ts`) so
`local/autoradio-deck` resolves under `/exact3/exact-pkg/` instead of hitting
the root SPA HTML.
(2) Refactored `paintControls` in `mobile/Autoradio3/surface-web.ts` to share
reference-counted CSSOM rules keyed by `(list, card, isSample, gap, seed % 7,
roundedW x roundedH, palette)` with single-pass reverse `deleteRule` teardown
instead of allocating one ~92 KB SVG+PNG rule per element and running O(N^2)
`indexOf`/`deleteRule` on unmount (with unit coverage in
`mobile/Autoradio3/surface-web.test.ts`).
(3) Updated desktop CSS in `mobile/Autoradio3/package-web.mjs` so minimized
desktop `DeskWindow` frames (`@media (min-width:840px) [data-testid^="frame-"][inert]`)
release GPU layers via `visibility:hidden;content-visibility:hidden` while
preserving DOM and scroll state, and replaced per-story `paper-field-*`
`translateZ(0)` compositing with a single composited `[data-testid="paper-page"]`
layer inside the visible desktop Paper frame.
(4) Guarded Ask history `height` and `ask-turns` `max-height` in
`mobile/Autoradio3/app.contract` with `max(0, ...)` against
`keyboardHeight > height` (`CommitRefused`), and updated `createWebMesmLoader`
in `mobile/AutoradioLab/mesm-tts.ts` (with tests in `mesm-tts.test.ts`) to
cache in-flight `sharedFiles`/`phononFiles` promises and check
`signal?.aborted` after `heartRuntime`, module load, and `pv.createEngine`.

Why: Live Web Exact 3 profiling confirmed 100% Chrome SRI errors and WebKit
unhandled `pageerror`s from unscoped `/exact-pkg/`, 9-12 MB CSSOM bloat and
multi-second WebKit hangs from unshared per-row Rothko rules, hundreds of
megabytes of desktop Paper GPU composited backing store kept alive even when
minimized, negative Ask scroll heights when virtual keyboard height exceeded
viewport height, and duplicate concurrent Mesm asset fetches / leaked Phonon
WASM heaps during rapid voice switches.

Proof: `python3 -I scripts/check-autoradio-native-boundary`,
`python3 -I scripts/check-entries`, and `python3 -I scripts/check-doc-standing`
all pass; `bun test mobile/Autoradio3/` (182 pass, 0 fail);
`bun test mobile/AutoradioLab/mesm-tts.test.ts` (42 pass, 0 fail);
`check-mobile.sh` passes across web, ios, and android; static Web
`regressions.mjs`, Chromium `theme-check.mjs` (including byte-identical desktop
Paper Simplex dismissal and inactive-window scroll preservation), and WebKit
`theme-check.mjs` all pass; Playwright before/after measurements on the static
Web build prove 0 console/page errors and 0 unscoped `/exact-pkg/` requests,
Radio All (100 rows) CSSOM dropping from 102 rules / 9,105.3 KB to 10 shared
rules / 716.8 KB, WebKit Radio(All)+Paper+Reader+theme-switch dropping from
16.25 s (with MIME `pageerror`) to 5.98-9.71 s (0 errors), and Chromium CDP
`LayerTree` on desktop 28-story Paper (1440x900 @ 2x) dropping from 151 layers
(222.35 MB open) / 152 layers (112.66 MB minimized) to 26 layers (92.01 MB open)
/ 19 layers (53.00 MB minimized), and on 100-story Radio(All)+Paper dropping
from 371 layers (813.58 MB open) / 372 layers (446.10 MB minimized) to 26 layers
(389.28 MB open) / 19 layers (257.67 MB minimized).

Replaced: Unscoped `/exact-pkg/` pass-through in `package-web.mjs`, per-element
CSSOM rule allocation and O(N^2) `indexOf`/`deleteRule` teardown in
`surface-web.ts`, per-story `paper-field-*` `translateZ(0)` compositing and
retained minimized desktop frame GPU layers, unguarded Ask height expressions in
`app.contract`, and unshared/unchecked Mesm web loader fetches and Phonon engine
instantiation.

Undo: Revert this commit (`git revert <sha>`).
