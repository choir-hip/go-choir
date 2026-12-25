---
date: 2026-12-25
title: uncropped story artwork in Autoradio native PiP and Lock Screen / Dynamic Island
class: orange
---
What: Native Autoradio now shows story and editorial artwork uncropped (aspect-fit /
contain). `RadioPiPRenderer.drawArtwork` scales by `min(width / iw, height / ih)`
so portrait and panoramic stills sit centered over the painted Rothko ground instead
of being aspect-fill cropped. `NowPlayingArtworkFraming.framed` (pure CoreGraphics,
macOS and iOS) mats non-square Lock Screen / Dynamic Island artwork aspect-fit onto a
square `#141213` canvas, while square artwork within 1 px (podcast covers) is
returned unchanged full-bleed; `NowPlayingArtwork.make` uses the framed square image
and its size for `boundsSize`.

Why: Aspect-fill clipped the edges of non-square story photos in the iOS Picture-in-
Picture track, and the Lock Screen / Dynamic Island center-cropped non-square
`MPMediaItemArtwork`, cutting off story details and heads. Scrim, Verdigris Simplex
mark, typography, credit and caption layout are unchanged.

Proof: not proved on a device. Through the Mac build lock with Xcode `DEVELOPER_DIR`:
`NowPlayingArtworkTests` (11/11), `PlaybackContinuityTests` (7/7), and
`RadioPiPTests.testRendererDrawsArtworkAspectFitUncroppedForPortraitAndPanoramic`
pass, and iOS `xcrun --sdk iphoneos swiftc -typecheck` exits 0. Three pre-existing
`RadioPiPTests` motion-timer tests (four assertions) require `ProcessInfo.thermalState == .nominal`
and fail identically on base `32fe2e29a` when this host reports `.fair`.

Replaced: the aspect-fill crop in `RadioPiPRenderer.drawArtwork` and the raw non-square
image handed to `MPMediaItemArtwork` in `NowPlayingArtwork.make`.

Undo: revert the commit.
