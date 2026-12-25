---
date: 2026-12-24
title: Rothko fields without strokes, on a painted ground
class: orange
---
What: In the Exact app and on the landing page a field's interior is three soft washes, each stretched once over the field, in place of 1,500 strokes on a tile that repeated across wide windows. In the Exact app (phone and `/exact/`): the background of the whole window is painted too, with two hung blocks, once behind everything; the line where the menu's list meets the App Dock is a band of ragged coats; and the three window buttons are dabs of paint in pigments that stand 3:1 on every theme. Slow machines keep the flat, cheap form. Rules: C14, C16, C17 and C18 of the [design system](../design/rothko-design-system-2026-12-24.md).

Two faults were found on the way and corrected ([record](../problems/brush-pictures-missing-and-capable-machines-marked-slow-2026-12-24.md)): the landing page's pictures never reached the live site, and the local test server dropped a script under load, which left some test pages with flat fields. As a precaution the fast mode now times only scrolls made by a person, and needs three late ones.

Why: Owner, 2026-12-24, on the live fields: the mottled backgrounds are too much, "make them Rothko-like again, with LESS visible brush strokes"; the window's background "should also be a Rothko field"; the line above the App Dock is sharp; the window dots should be "blended layered dots of paint rather than plain circles".

Proof: seen in the built app in Chromium and WebKit at 2000 by 1070 and 390 by 844, dark and light, with the menu closed and open. Tests: B1 to B11 in `rothko-brush.test.ts`, D1 to D6 in `rothko-dab.test.ts`, S3 in `slow-host.test.ts`, the solver's twenty. Not proved: the owner's eye; the iPhone and Android apps, which need a new build.

Replaced: the stroke pictures and their tiling (`brush.mjs`, `brushTiles`), `frontend/src/lib/surface/brush/*.png` (now `brush-pictures.js`), each page's own ground, the plain window circles.

Undo: revert the commit.
