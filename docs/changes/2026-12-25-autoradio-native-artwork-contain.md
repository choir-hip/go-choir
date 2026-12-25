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

Proof: not proved on a device. Local package tests pass through the Mac build lock:
`/usr/bin/lockf -k -t 7200 ~/.cache/autoradio-mac-build.lock swift test --package-path mobile/AutoradioKit --filter "RadioPiP|Artwork|PlaybackContinuity"`,
including `testRendererDrawsArtworkAspectFitUncroppedForPortraitAndPanoramic` and
`testA11_NonSquareArtworkIsFramedAspectFitContainedOnMatteAndSquareStaysFullBleed`.

Replaced: the aspect-fill crop in `RadioPiPRenderer.drawArtwork` and the raw non-square
image handed to `MPMediaItemArtwork` in `NowPlayingArtwork.make`.

Undo: revert the commit.
