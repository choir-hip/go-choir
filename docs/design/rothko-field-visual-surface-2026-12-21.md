# The Rothko field (`rothko_field`): canonical design

Standing: governing | kind: decided | settled-by: owner directions of 2026-12-21, 2026-12-23 and 2026-12-24 | note: the one design of the field for the choir.news landing page and the Exact app. Rewritten 2026-12-24 when the contour and the paint were redesigned; the earlier text (harmonic edges, WebGL2 shader, lab, benchmark) is in git history at `0716d0f23`.

The visual surface is called the **Rothko field**; its identifier is `rothko_field`, not `rothko_rect` (owner, 2026-12-21).

## 1. What the owner asked for

- 2026-12-23: "each rectangle should be basically one color tone, just painterly blended together. The multiple colors come from neighboring color fields." And: "the particular irregularity is a function of the content within it."
- 2026-12-24, from two iPhone screenshots: the fields' "shape is too regular — they look like flags/waves. We actually had this problem a few days ago before we designed them as deterministic intricate irregularities derived from their hashed content."
- "We are looking to replace all rects/rounded rects with Rothko fields."
- "The point is to transcend the notion of flat design vs fake depth. Rothko fields imply a kind of higher dimensionality by which both the field and its background are a floating projection that blends together."
- "The Rothko fields on the landing page should be larger so they give margins for the text inside them."

## 2. Why the old field was a flag

The edge was the sum of four sine waves of about one cycle per side, evaluated on one plane for all four sides. Three things followed. One smooth hump per side is what a flag looks like. The top and the bottom edge took nearly the same wave, so the band swayed as one piece of cloth. And of twelve candidate wave sets the code kept the one with the *largest* swing, so the most flag-like always won. On the app a second fault added to it: one drawing 640 by 220 was stretched over every size, so a 120-point dock button got the edge of a wide card squeezed five times.

No choice of amplitudes repairs a sum of long sines. The generator is replaced.

## 3. The contour

A field's edge is what a hand leaves, not a function plotted along a line. Each of the four sides is painted on its own, clockwise from its corner, in points of real length:

| Part | What it is | Why it is not a wave |
| --- | --- | --- |
| Pulls | the side is laid in strokes of unequal length (heavy-tailed); each has its own level and lean, and meets the next in a lap that is short or long | no period: lengths are drawn, not divided |
| Deckle | value noise at four scales (about 52, 21, 9 and 4 points) on irregular knots | multi-scale; no single scale carries the edge |
| Wetness | a slow noise that multiplies the deckle | a stretch is quiet and the next is ragged |
| Incidents | sparse bites and overruns, steep on one side and long on the other | rare, asymmetric, placed by drawn gaps |
| Corners | each moved outward and worn by its own amount | no two corners agree; no radius |

Rules:

1. **Content-addressed.** The seed is SHA-256 of the content, or of the identity and the content as one string when there is an identity (not an XOR of two digests, which is 0 when they are equal). The same content at the same size is the same contour on every device. One byte changes it.
2. **Four independent sides.** Every side, coat and feature has its own random stream, so no two edges sway together.
3. **Real length.** Feature sizes are in points. A small button is painted with a somewhat finer brush than a window; it is never the window's drawing scaled down. A window-sized piece (shorter side past 480 points) is painted with half the reach and half the swing, or its edge would crowd its neighbours. The box is rounded up to 4 points, never down.
4. **Growth extends, it does not redraw.** Features are drawn in order from the side's first corner, so a card that grows by a line keeps the edge it had.
5. **The irregularity lives outside the box.** The opaque body always covers the element's own box except at the worn corners; the rim, bites and glazes are outside it. So padding is always text margin, at every size, and content inside the box never needs clipping.

## 4. The paint: glazes, not filters

A field is a stack of translucent coats. Every coat has **its own contour**, so their edges never coincide, and coverage falls off through many ragged steps instead of one line:

| Coat | Colour | Reach beyond the body | Opacity |
| --- | --- | --- | --- |
| Projection, four coats | undercoat, then halo | far to near | 0.07 to 0.16 each |
| Rim, four coats | body | near | 0.16 to 0.55 each |
| Body | body | none | 1 |
| Scumble, two bands of two coats | halo | inside the body | about 0.1 each |

This is how the owner's point is carried. The undercoat and halo bleed into the ground and the ground shows through them, and neighbouring projections overlap and mix. There is no edge at which the field stops and the background starts, so neither is in front. A flat box says "one plane"; a shadow or bevel says "a plate above a plane, lit from there". The field says neither: **no box, no radius, no border, no shadow, no bevel, no gradient that fakes a light.** The projection is even on all sides and is a pigment, never a darkening offset downward.

There is no blur, no turbulence and no GPU context. The softness is in the geometry. So the browser and the native hosts draw the same paths, the cost is a few filled paths, and a moving window repaints nothing.

Colour:

- Each coat carries its transparency as `opacity`, never `fill-opacity` or an alpha colour: with those, WebKit sometimes painted a window's coat in the fill of another drawing (7 of 54 loads; 0 of 135 with `opacity`).
- One field, one tone. On the app the body of an ordinary surface is exactly the theme's own `paper2` (cards), `paper` (windows, bar, sheet) or `accent` (the one action), so every text contrast the theme guarantees still holds. The undercoat takes the accent's own hue while its lightness and chroma stand between the page and the accent. A straight line between crimson and teal passes through grey, which is a mud. Content picks between the theme's two accents.
- Transclusion fields and dock buttons keep the tonal families of 2026-12-23 (`fieldPaint`), with every coat held at 4.5:1 or better.
- On the landing page the coats are fitted to WCAG AA against every ink, as before.

### 4.1 Mottled brushwork interior (T2) and flat floor (T1/T0)

On full-resource devices (T2), every field with a short side of at least 40 pt overlays three shared 320×320 toroidal opacity-only PNG coats (`pigment`, `light`, `dark`), tinted per body/underpainting/ink set within `BRUSH_DEPTH = 0.055` OKLCH lightness and `BRUSH_PIGMENT = 0.275` ground share while keeping every ink above its contrast gate across every mixture of the coats. Tiles cover both the box and its solid-contour margin (`ceil(2.9 * amp)`, keeping phone cards and the fixed bar single-tiled) on integer coordinates so no seam or cutoff appears, and the stack is clipped to the solid contour (the body's edge, or the innermost solid coat of a veil so strokes never enter a veil's translucent margin). On low-memory (`deviceMemory <= 2`), data-saving (`connection.saveData === true`), `prefers-reduced-transparency: reduce`, disabled, ground, tiny (< 40 pt), or T1/T0 surfaces, the interior stays flat.

## 5. Where it is

| Part | Path |
| --- | --- |
| Digest and generator | `frontend/src/lib/surface/digest.js`, `geometry.js` (`rothkoGround`) |
| Colour | `frontend/src/lib/surface/color.js` |
| Brushwork generator & coats | `skills/rothko-surfaces/brush.mjs`, `frontend/src/lib/surface/brush.js`, `frontend/src/lib/surface/brush-pictures.js` |
| Landing page | `frontend/src/lib/surface/field-surface.js` (Svelte action `rothkoField`), `PublicLanding.svelte` |
| App, generator, brushwork and colour | `mobile/AutoradioLab/rothko-field.ts`, `mobile/AutoradioLab/rothko-brush.ts`, `mobile/AutoradioLab/assets/brush/*.png` (tests hold landing page and app identical) |
| App, components | `mobile/AutoradioLab/ground.contract`: `Ground` (a theme tone), `FieldWell` (around a text input), `FieldGround` (any colours); `members-ground.contract` |

On the app a surface puts `Ground(seed=..., tone=...)` first inside itself. `Ground` learns its own size from the element resize event and asks the root for a contour at that size; until the answer comes (one frame) it shows the plain tone. The answers are kept by seed and size: six sizes of a seed, 300 in all. A surface on screen left with none asks again, and each such loss makes room for one more, up to 1200.

Inside a desk window a page paints no ground of its own; the window's field shows through, so its worn edge is not covered by a square. Only the window's body clips. A pointer resting on a button makes the button a little more transparent, words and paint together (`app.json`, web only), in place of Exact's own rectangle of wash, and the outline of a resize is a field of reading ink.

## 6. What must be a field, and what is not

Every filled surface is a field: cards, lists, wells, the menu sheet, the bar, desk windows, text inputs, the accent action, dock buttons, transclusions, reader notices, toasts. Photographs keep their pixels and sit inside a field as in a mat, square and unrounded (on the landing page they are masked by the field).

What lies over the page, the menu sheet and the bar, is a `Veil`: the same paper field, thin at its margin and solid under its words (owner, 2026-12-24: "we can have translucent Rothko fields as well"). Its content stays inside the padding it names, also while it scrolls.

Not fields: a video and the frame of a mail's original page (their content fills them), full-screen pages (they are the ground), the traffic lights, progress tracks, accent marks a few points wide, and loading bars standing for lines of text.

## 7. The landing page's margins

Because the body covers the element's box, padding is the margin the reader sees. On a phone a field's text stands at least 20 px from the element's edge, and the rim adds to it. Fields are set far enough apart for their projections to meet without their bodies touching.

## 8. How it is checked

- Not a flag: after removing its straight lean, the best single sine explains less than 60% of an edge's variation on average (the old generator is the control and must fail), and opposite edges are uncorrelated on average.
- Per content: changed content moves the silhouette by a visible amount; no two of many contents agree.
- Growth: adding height leaves the top edge where it was.
- Containment: the body covers the box away from the corners, at every size used.
- Parity: the landing's generator and the app's agree byte for byte.
- No contract draws a rounded or shadowed filled box outside the list in section 6.
- Screenshots in WebKit and Chromium; the owner's phone is the last word.
