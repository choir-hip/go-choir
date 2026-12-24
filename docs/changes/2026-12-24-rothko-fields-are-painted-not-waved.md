---
date: 2026-12-24
title: Rothko fields get an intricate hand-painted contour, blend into their ground, and replace the rectangles of Exact Web and the landing page
class: orange
---
What: A field's edge is now painted: each side on its own, in unequal strokes, with raggedness at four scales, dry and wet stretches, bites and worn corners, all drawn from the digest of the content and in points of real length. A field is thirteen translucent coats, each with its own edge, so it has no line where it ends and its ground begins. Every filled surface of the app is a field: cards, lists, text inputs, the menu, the bar, the dock, desk windows, chat, the queue, reader notices, theme previews. The landing page's fields are larger, with at least 20 px between the text and the edge. [The design](../design/rothko-field-visual-surface-2026-12-21.md).
Also: the hint in eleven text inputs was nearly unreadable on dark themes and is now in the theme's muted ink; a pointer resting on a row no longer draws a plain rectangle; pages inside a desk window let the window's field show through.
Why: Owner, 2026-12-24, from an iPhone: the fields' "shape is too regular — they look like flags/waves"; "We are looking to replace all rects/rounded rects with Rothko fields"; "both the field and its background are a floating projection that blends together"; the landing page's fields "should be larger so they give margins for the text inside them".
Proof: local only so far. A test holds that no edge is explained by one sine wave (the old generator fails it), that content changes the silhouette, that the body covers its box, that the page and the app draw the same field, and that no contract draws a rounded or shadowed box outside a short list. Screenshots in WebKit and Chromium at phone and desk widths, dark and light themes, and in Safari on an iPhone simulator (iOS 27.3). Not proved on the owner's phone.
Replaced: four-sine edges, the WebGL2 shader with its lab page and benchmark, the SVG turbulence and blur filters, the radius and shadow of cards, sheets and windows.
Not changed: a theme that asks for native glass keeps it on iPhone and Android. A desk window has the tone of the desk under it in Rothko, so its projection is most of what marks it.
Undo: revert the commit.
