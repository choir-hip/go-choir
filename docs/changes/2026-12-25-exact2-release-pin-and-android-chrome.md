---
date: 2026-12-25
title: Exact moves to exact2-release 69f766497, and the system bars follow the app's theme
class: orange
---
What: `mobile/exact.pin` moves from `0aaf1c792` to `69f7664971408e43c69ccf5613ce195e65bc3f61` (`exact2-release`). Patches 0002, 0003, 0005 and 0006 are re-made against it; 0004 is dropped, fixed upstream. `scripts/exact-env.sh` passes `HERMES_LEAN_SYS_DIR_armv7_linux_androideabi` to Android builds and `scripts/hermes-armv7-ibex2.patch` records the Ibex builder change for an armv7 Hermes bundle. `app.contract` sets `status-bar-style` and `navigation-bar-style` from the theme's scheme, and `defaultTheme()` says it is dark, as its paper is. The bar styles are shared, so the iPhone status bar follows them too.

Why: ship Android on Exact 2 first. The release branch turns off Android 15's navigation scrim and accepts armv7 Hermes bundles. Without a style each bar follows the element's ink or the phone's scheme, not the theme.

Proof: in a scratch clone, the four patches pass `git apply --check`, apply and reverse in order; `app.contract` compiles; `drag-timeline-flag.test.mjs`, `pan-release.test.mjs`, `themes.test.ts`, `android-package.test.ts`, and `test_android_model_runtime.py` pass. In `qa-mac` at `exact2-release` `69f7664971`: `AR_VARIANT=lab-one mobile/scripts/build-lab.sh ios --no-install` built and signed `Autoradio 1 Dev.app` (`Build complete!`, zero `error:`); dry-run `scripts/build-exact-web` passed (`app.js` `1.2M`, `app.plan` `2.5M`); `gradle.lockfile` and `gradle-verification.xml` were regenerated for `androidx.core:1.17.0` via `build-lab.sh android --write-locks` (`BUILD SUCCESSFUL in 1m 32s`), then rebuilt strictly (no `--write-locks`) and installed on Motorola `ZY22H5K8QR` (`arm64-v8a`, `BUILD SUCCESSFUL in 48s`, installed in `4.7 s`); screenshot capture (`1080x2400`) verified the 3-button system navigation bar sits over the dark crimson Rothko ground (mean RGB `73.5, 22.4, 25.1`, `0.00%` near-white) with light icons and no crash in logcat. Not yet proved: Galaxy A13 `armv7` build/install (needs an `armv7-linux-androideabi` Hermes bundle) and screen-off background playback soak.

Replaced: Exact `0aaf1c792`; patch 0004; a `light` scheme on the built-in default theme.

Undo: revert the commit; in the build tree take the new patches off and run `scripts/setup-exact.sh` again.
