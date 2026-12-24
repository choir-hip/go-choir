---
date: 2026-12-24
title: The Simplex menu, the bar and the cards are Rothko fields on every platform; native glass is gone
class: orange
---
What: In the iPhone and Android apps, themes that asked for native glass (Chrome Pastel, Depth, Gzhel, Lantern, Liquid Metal) drew the menu sheet, top-level cards and, with Newsprint and Signal, the bottom bar as the platform's rounded glass plate. They are now the same Rothko fields a browser already showed. No contract names a native material, and a test holds that. The theme values only the glass read (`lens`, the sheet's material and two backings) are removed; an older theme that still names them installs and draws fields.
Why: Owner, 2026-12-24: "I want the simplex menu to use Rothko fields on all platforms."
Proof: local only: the contract build, the unit tests and the contract tests of the menu and the bar. Not proved on a device: the native apps need a new build. The browser version draws what it drew before.
Replaced: `backgroundMaterial` glass in `ui.contract` (Card, Layer) and `bar.contract`, and the lens styles A, B and C (2026-12-18).
Not done here: translucent fields, which the owner also asked for; the design system decides their rule first.
Undo: revert the commit.
