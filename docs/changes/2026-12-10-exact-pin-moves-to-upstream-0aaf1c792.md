---
date: 2026-12-10
title: The Exact pin moves to upstream 0aaf1c792, and patch 0001 is dropped
class: orange
---
What: `mobile/exact.pin` moves from 8552d20f9 to 0aaf1c792 (upstream main, 2026-12-09; 2,494 commits). Patch 0001 (the iOS Markdown editor hides all syntax) is dropped with its Kit tests, 0002 (a package's shared libraries reach the APK) is re-anchored, 0003 (Media3 for an app that plays in the background) is unchanged. Two seam changes are adapted: Android's `PlaybackService.claim` now takes an artwork loader and a `lost` callback and no longer pauses a player whose claim it drops, so `DeckMediaEngine` pauses, releases the session and holds its item itself (`playbackLost`); and on iOS a capture claim returns before the session is active, so `ExactSessionOwner.claim` waits for Exact's `active` (or `refused`, or a five-second deadline) before it returns. `android-package.test.ts` checks the new claim call; `test_android_model_runtime.py` names the new pin.

Why: the owner wants the pin moved routinely ("we're going to be writing the latest versions of Exact for some time", 2026-11-20). Upstream `d356da1f8` now hides Markdown syntax on Apple outside the blocks the selection touches, measured as drawn, which covers most of what 0001 did; re-making 0001 against the rewritten editor would have broken that measurement.

Proof: not proved. Read in a scratch clone of upstream; `git apply --check` of 0002 then 0003 in order on a clean 0aaf1c792 passes, and so does `--check -R` of each afterwards; the old three patches come off 8552d20f9 cleanly by the README's procedure. `app.json` validates against the pin's schema. The Swift change typechecks under Swift 6 against stubs of the seam; the Kotlin change is not compiled. `bun test` in `mobile/AutoradioLab` passes. The first build at the pin is the lead's (claim 20261210T0551Z-exact-pin-0aaf1c792-compiles-first-try). Residual: in the Markdown block being edited the marks now show, dimmed; safe-area layout moved to content owners on every native host, so the first screenshots should check the bottom bands.

Replaced: the 8552d20f9 pin, patch 0001 and its `MarkupSyntaxHidingTests`, the old 0002.

Undo: revert this commit; in the build tree take the patches off `.exact-src` first (`git -C mobile/.exact-src apply -R` of this commit's 0003 and 0002), then run `setup-exact.sh`, which checks out 8552d20f9 and applies the old three.
