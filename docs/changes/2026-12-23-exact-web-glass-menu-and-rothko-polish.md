---
date: 2026-12-23
title: Exact Web menu and dock opacity, and Red Rothko color field
class: orange
---
What: On the web only (`inBrowser`), the menu sheet (`Layer`) and the lens of a glass theme (`BarShell`) name no material and carry a nearly opaque paper backing (0.98 and 0.96) with `backdrop-filter="blur(20px)"`; a `Card` is never glass there and the menu's wells are a slightly stronger wash. Native hosts keep the material, no blur and the old 0.14/0.10 whisper. On every host, the Color Field's two 6px repeating cross-hatch layers are gone from `fieldGround` (a theme's `field.toothOpacity` is still accepted and no longer drawn), the gold glow on the ground, cards and sheet crown is much weaker and the field's own elevated crimson carries the light.

Why: owner QA on choir.news/exact: the menu showed the windows through it on the five glass themes, and Red Rothko read as a plaid mesh with a tan smudge on a desktop monitor. The stylesheet draws a material's tint on the web, but the contracts' own `background-color="transparent"` overrode it.

Proof: `contract build app.contract` and `bun test` in `mobile/AutoradioLab`; `agent web` screenshots at 1280x800 of the menu on Rothko and on Gzhel (a dark card behind the sheet shifts it by 4 levels of 255, 12 at 0.94). Not proved: the deployed site, a native build, and the blur itself, which was not seen to act in the Gzhel screenshot (text behind stayed sharp), so legibility rests on the backing. No 1px edge was drawn: the owner's no-line rule (RT3, R3, R4) forbids it, so the sheet is separated by backing and shadow.

Replaced: a transparent sheet and dock under a 0 to 0.14 backing on the web; the cross-hatch tooth; 0.22 to 0.26 glows.

Undo: revert the commit.
