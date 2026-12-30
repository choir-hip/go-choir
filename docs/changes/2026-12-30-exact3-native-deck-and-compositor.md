# Exact 3 shared native deck (`local/autoradio-deck`) and Paper compositor fix

**What:** Added the `local/autoradio-deck` Exact 3 local module (`mobile/Autoradio3/deck/`) and wired it into the single-source `mobile/Autoradio3/app.contract` and `stage-app.sh` so iOS, iPadOS, and Android run the same shared UI and editorial logic as Web while delegating voice synthesis, playback, audio focus/session, foreground media service, and lock-screen/system transport controls to native code with zero Exact host patches. Also completed the desktop Paper Simplex dismissal compositor fix in `mobile/Autoradio3/package-web.mjs` by promoting `field-contour` and its child `<svg>` coats alongside `field-strokes` (`transform: translateZ(0)`), tightened `theme-data.mjs`'s Android serif regex to exclude `sans-serif`, and included the full SIL OFL 1.1 text in `android-fonts/LICENSE.txt` staged into Android assets.

**Why:** Web keeps its proven `<audio>` + `cut-web.ts` + `surface-web.ts` path untouched, while iOS and Android need uninterrupted playback across story boundaries in the background, real pause/resume/seek/rate on synthesized summaries and HTTPS podcast enclosures, and system transport controls without maintaining host patches or a separate mobile UI fork. Live Chromium verification on `https://choir.news/exact3/paper` after `c29d2ef553` showed `paper-field-0` had zero pixel diff while `paper-field-1`/`2` still differed by 1–3/255 LSB on `field-contour > svg`; live A/B testing proved promoting both `field-contour` and `field-strokes` restores byte-identical pixels (`identical: true`).

**Proof:**
- `exact check web`, `exact check ios`, `exact check android`: 0 errors on all three targets.
- `bun test mobile/Autoradio3/`: 171/171 pass.
- `scripts/check-autoradio-native-boundary`: holds (`Deck.kt` and `DeckService.kt` listed as native voice/audio boundary; ceiling unchanged at 30/2760/12).
- Unpatched Android release APK (`exact-android-tool verify-hybrid` PASS) installed on Moto G Stylus 5G (2023): verified live Play (`DeckService` foreground `mediaPlayback`, `MediaSession` `PLAYING`, Noto Serif + progress ticking), automatic look-ahead progression across story boundaries, Reader navigation without interrupting audio, background `KEYCODE_HOME` + two system `NEXT` + `PAUSE` + `PLAY` (Resume) + foreground sync without double-advance, and clean system `STOP`.
- Unpatched iOS Simulator bundle (`exact-apple-tool build simulator core` PASS): verified on slim iPhone and slim iPad simulators.
- Web `regressions.mjs`, Chromium and WebKit `theme-check.mjs`, GitHub Actions CI, and live `https://choir.news/exact3/` verification (pending landing/publish).

**Replaced:** Native reliance on Exact's stock `<audio>` element for shared Autoradio 3 builds (eliminating the need for `apple-continuation.patch` and `android-continuation.patch` once the legacy mobile fork is deleted in Wave 4).

**Undo:** `git revert <commit>`.
