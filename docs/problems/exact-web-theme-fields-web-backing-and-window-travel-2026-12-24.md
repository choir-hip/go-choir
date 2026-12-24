# Exact Web: flat dock tiles on several themes, web blur backing, short-landscape window travel and first-frame Reduce Motion (2026-12-24)

Status: fixed and deployed 2026-12-24 (`420e80815`), checked on the live site in WebKit and Chromium; no real iPhone or iPad yet.
Mutation class: orange.

## Problem

On iPhone/iPad Safari at `https://choir.news/exact/`, dock buttons on several
themes were plain sharp rectangles, window dragging stuttered, and there was
less motion than on Android Chrome. Separately, at 844x390 the desktop work
area is 262 px high and the 240 px minimum window height left a window only
22 px of vertical travel. The fallback theme shown before stored settings load
had `reducedMotion=false`, so launch and page animations started even when the
system Reduce Motion was on.

## Evidence

Pixel samples of the screenshot showed Chrome Pastel, not Gzhel. Rothko is the
default in both schemes, and WebKit and Chromium both draw the organic fields
there; a theme without a `field` block went through `flatFieldPaint` and painted
a sharp `paper2` rectangle. The web bar (`BarShell`) and menu sheet (`Layer`)
had a 20px `backdrop-filter: blur(20px)` behind a 0.96/0.98 page-colour
backing; the bar is 1160x138 on a tablet-sized page. In WebKit at 844x390 a
trusted touch drag moved the window 22 px (height 240, work area 262). In both
WebKit and Chromium at 393x852 with `prefers-reduced-motion: reduce`, the first
frame ran `launchZoom` (1.7 s), `launchSpin`, `launchBreathe`, `launchBlade0-2`,
`pageIn` and `launchFadeOut`. The iPad stutter was not reproduced: on a Mac,
frame times were the same with and without the web blur. The phone's Reduce
Motion setting is unknown.

## Belief

The dock appearance was a theme gap, not a WebKit/Chromium difference: every
theme should paint the same content-addressed organic field, with themes that
have no `field` block deriving one tonal family from their own `paper2`, accent
and accent2 (varied deterministically by identity, standing out from paper and
paper2, fg >= 4.5:1 on every coat). The web blur behind a nearly opaque backing
was a likely contributor to the iPad stutter, NOT a proven cause; removing it
and using a fully opaque backing should keep legibility and stop recomputation
when windows move beneath the bar or sheet. The window minimum should depend on
the work area so a short landscape phone leaves at least a third of the work
area as vertical travel while desktop and iPad frames stay unchanged and the
title bar stays on screen. The first-frame theme should resolve motion tokens
for `vp.prefersReducedMotion`.

## Fix

- Every theme paints the organic field; `flat` and the flat branch are gone.
  Loading placeholders in `DockTile` and `reader.contract` no longer draw a
  sharp rectangle. The old test "a theme without field gets one flat square
  block" was replaced because the owner's report changes that design.
- The web bar and sheet have no `backdrop-filter` and an opaque page-colour
  backing; native glass is unchanged.
- `desk-layout.ts`, `desk-stage.ts` tests and `members-deskstage.contract`
  lower the minimum height on short work areas: at 844x390 the default window
  is 174 px tall (min 174), giving 88 px vertical travel (a third of 262 is
  87.33 px); desktop and iPad keep 240 and their default frames.
- `spine.contract` derives the first frame from
  `firstTheme(vp.prefersReducedMotion)` until the theme resource first answers.
- Found in review and fixed before landing: `pending()` is true on a refresh
  too, so every theme change flashed the default theme; `fieldPaint` threw on
  `rgb()` and 8-digit hex, which installed themes may use; saturated text on
  black (`#FF5050`) got coats at 2.95:1.

## Remaining error

An installed theme whose text only just clears 4.5:1 on its paper, and whose
`paper2` equals `paper` (`#007A00` on white), gets a field painted in `paper2`,
which cannot be seen. No bundled theme does; before this change such a theme
had the same flat colour.

Not proved on a physical iPhone or iPad. The iPad
stutter had another cause, found later the same day: Safari cancelled the drag
([record](exact-web-window-drag-stops-on-ios-2026-12-24.md)). Neither blur nor
Reduce Motion had anything to do with it. Browser proof is Playwright WebKit
and Chromium on a Mac, against a local build and then the live site.
