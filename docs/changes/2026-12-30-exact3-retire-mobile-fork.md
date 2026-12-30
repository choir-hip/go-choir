---
date: 2026-12-30
title: Retire Exact 3 mobile UI fork and lock single-source native boundary
class: orange
---

What: Deleted the 13 legacy mobile-fork files under `mobile/Autoradio3/` (`mobile.contract`, `stage-mobile.sh`, `mobile-front.ts`, `mobile-field.ts`, `mobile.test.contract`, `transport.test.contract`, `mobile-reader-tests.mjs`, `check-apple-continuation.py`, `apple-continuation.patch`, `android-continuation.patch`, and `narration/`). Rewrote `mobile/Autoradio3/build-mobile.sh`, `mobile/Autoradio3/check-mobile.sh`, and `mobile/Autoradio3/check-android-transport.py` to build and verify exclusively from `stage-app.sh` / `app.contract` with `local/autoradio-deck` and zero host patches. Hardened `scripts/check-autoradio-native-boundary` (with selftest coverage in `scripts/selftest-check-autoradio-native-boundary`) to cover `mobile/Autoradio3/` and refuse any `.patch` file or any `.contract` outside `mobile/Autoradio3/app.contract` and `mobile/Autoradio3/deck/module.contract`, updating `scripts/autoradio-native-voice-list.txt` accordingly (non-voice ceiling unchanged at `30/2760/12`). Fixed the 1-shot live Chromium `/exact3/paper` Simplex dismissal pixel shift in `mobile/Autoradio3/package-web.mjs` by promoting `[data-testid^="paper-field-"] [data-testid="field-contour"]` and `[data-testid="field-strokes"]` with `contain:paint;transform:translateZ(0)` instead of promoting every inner `>svg` layer individually (CDP `LayerTree` diff showed inner `field-strokes>svg` composited heights flipping by 1 px across first overlay dismissal; 3/3 identical on live `/exact3/paper`). Updated `docs/current-architecture.md` and `docs/reference/EXACT.md`.

Why: Permanently retire the parallel mobile UI fork so Web, iOS, and Android share one `app.contract` root enforced mechanically in CI, and restore byte-identical live Chromium Paper dismissal on `https://choir.news/exact3/paper`.

Proof: `python3 -I scripts/check-autoradio-native-boundary` passes (`30 files, 2760 lines, 12 interface names`); `EXACT3=<pinned f8b8fc9bf6> bash mobile/Autoradio3/check-mobile.sh` passes across `web`, `ios`, and `android`; `bun test mobile/Autoradio3/` passes (`171 pass, 0 fail`); local static Web `regressions.mjs` and both Chromium and WebKit `theme-check.mjs` pass (`Paper dismissal { copies: 0, identical: true }`); live `https://choir.news/exact3/` verification pending deploy.

Replaced: The legacy `mobile.contract` / `stage-mobile.sh` / `narration/` fork and host `.patch` files; per-SVG `translateZ(0)` compositing rule on desktop Paper cards.

Undo: `git revert` this commit.
