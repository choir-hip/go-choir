---
date: 2026-12-24
title: The Simplex menu, the bar and the cards are Rothko fields on every platform, and the menu and the bar are translucent at their margin
class: orange
---
What: In the iPhone and Android apps, themes that asked for native glass (Chrome Pastel, Depth, Gzhel, Lantern, Liquid Metal) drew the menu sheet, top-level cards and, with Newsprint and Signal, the bottom bar as the platform's rounded glass plate. They are now the same Rothko fields a browser already showed. No contract names a native material, and a test holds that. The theme values only the glass read (`lens`, the sheet's material and two backings) are removed; an older theme that still names them installs and draws fields.
Also: the menu sheet and the bar are veils. The page shows through their outer margin (a sixth of it or more, the amount computed for each theme so that none of its own colours showing there is as strong as a mark; a bright photograph can be) and they are solid under their words. It is thinner paint, with eleven coats in place of thirteen and no blur. They are opaque when the person asked the system for less transparency. The menu's content now stays 12 pt inside the sheet while it scrolls.
Why: Owner, 2026-12-24: "I want the simplex menu to use Rothko fields on all platforms. And we can have translucent Rothko fields as well (if resources permit ofc)." Solid under the words because the owner reported on 2026-12-23 that the page read through the menu.
Proof: local only: the contract build, the unit tests and the contract tests of the menu and the bar; the menu and the bar seen in WebKit at phone width in Rothko, Rothko Daylight and Gzhel. Scrolling the front page under the bar costs the same as before (Chromium at a quarter of the processor's speed: median 16.7 ms and 95th percentile 18.6 ms a frame, both). Not proved on a device: the native apps need a new build.
Replaced: `backgroundMaterial` glass in `ui.contract` (Card, Layer) and `bar.contract`, and the lens styles A, B and C (2026-12-18).
Undo: revert the commit.
