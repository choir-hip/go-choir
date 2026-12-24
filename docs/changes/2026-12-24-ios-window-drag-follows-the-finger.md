---
date: 2026-12-24
title: a window dragged on iPhone or iPad follows the finger
class: orange
---
What: a local Exact patch (`mobile/exact-patches/0005-web-pan-keeps-its-touch-on-ios.patch`, one condition in `host/web/input-glue.js` and a test) stops a web `pan` from ending when Safari reports the pressed child losing the pointer to the pan's own node.

Why: the owner reported that dragging windows stutters on iPhone and iPad with Reduce Motion on or off. The drag was cancelled after a few points ([record](../problems/exact-web-window-drag-stops-on-ios-2026-12-24.md)).

Proof: iPad Pro 13-inch simulator, iOS 27.3 Safari, real touch input, the same 230-point drag: the window moved 7 points before and 230 after, with Reduce Motion off and on. Exact's `pan-release.test.mjs` with the new case fails without the fix (20 of 90 points) and passes with it; its `pointer-holder`, `pointer-capture`, `hold` and `pointer-replay` tests pass. Mouse drags in Playwright WebKit and Chromium stay exact. On choir.news/exact, built from `0716d0f23`, in the same simulator: a drag of 230 by 240 points moved the window 230 by 240. The owner confirmed on their real iPhone/iPad that dragging works (claim `20261224T1729Z-ios-window-drag-follows-the-finger`, true).

Replaced: nothing.

Undo: `git revert` the landing commit, take the patch off the Exact checkout (`git apply -R`), then `scripts/deploy-exact-web --rollback`.
