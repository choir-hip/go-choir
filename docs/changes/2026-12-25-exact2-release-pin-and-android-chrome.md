---
date: 2026-12-25
title: Exact moves to exact2-release 69f766497, and the system bars follow the app's theme
class: orange
---
What: `mobile/exact.pin` moves from `0aaf1c792` to `69f7664971408e43c69ccf5613ce195e65bc3f61` (`exact2-release`). Patches 0002, 0003, 0005 and 0006 are re-made against it; 0004 is dropped, fixed upstream. `scripts/exact-env.sh` passes `HERMES_LEAN_SYS_DIR_armv7_linux_androideabi` to Android builds and `scripts/hermes-armv7-ibex2.patch` records the Ibex builder change for an armv7 Hermes bundle. `app.contract` sets `status-bar-style` and `navigation-bar-style` from the theme's scheme, and `defaultTheme()` says it is dark, as its paper is. The bar styles are shared, so the iPhone status bar follows them too.

Why: ship Android on Exact 2 first. The release branch turns off Android 15's navigation scrim and accepts armv7 Hermes bundles. Without a style each bar follows the element's ink or the phone's scheme, not the theme.

Proof: not proved on a device: the Motorola (A13) check waits for the lead's build. No iOS or Android build was made at this pin. In a scratch clone, deleted afterwards: the four patches pass `git apply --check`, apply and reverse in order; `app.contract` compiles; `drag-timeline-flag.test.mjs` and `pan-release.test.mjs` pass. `themes.test.ts`, `android-package.test.ts` and `test_android_model_runtime.py` pass locally. Before an Android build the lead regenerates the Gradle lock files (`androidx.core` 1.17.0).

Replaced: Exact `0aaf1c792`; patch 0004; a `light` scheme on the built-in default theme.

Undo: revert the commit; in the build tree take the new patches off and run `scripts/setup-exact.sh` again.
