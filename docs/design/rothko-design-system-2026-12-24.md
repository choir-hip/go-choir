# The Rothko design system

Standing: undecided | kind: wanted | settled-by: the owner's verdict on the points in section 9 (base and veil amendment C13 both signed by Claude Opus and Gemini Neon on 2026-12-24; brushwork amendment C14 signed by both on 2026-12-24; the paged icon grid C15 drafted by Opus, rewritten by Neon and agreed by both on 2026-12-24; C14 amended and C16 to C18 designed by both on 2026-12-24 and merged) | note: the one merged design of 2026-12-24, written from two independent designs and signed by both, amended on 2026-12-24 with the veil (C13) after the owner retired N6 and with mottled brushwork (C14) for full-resource T2 fields; it builds on the governing [Rothko field design](rothko-field-visual-surface-2026-12-21.md) and does not replace it

Every filled rectangle in Choir is a Rothko field. The governing design says how a field is drawn. This one says which field to use where, how its colours follow from any theme, and how it gets simpler on a weaker machine and stays the same field.

The rules run as code. Where a sentence here could be read two ways, [solver.mjs](../../skills/rothko-surfaces/solver.mjs) is what it means, and [its tests](../../skills/rothko-surfaces/solver.test.mjs) hold this page's numbers to it. [cli.mjs](../../skills/rothko-surfaces/cli.mjs) answers a question about one surface, checks every theme, and writes the prototype page. An agent reads [SKILL.md](../../skills/rothko-surfaces/SKILL.md). No product code uses any of it yet.

## 1. Primitives

**P1. Ground.** The page's own plane. Its edge is off the screen, so it has no contour.

**P2. Field.** The only filled shape. It is a pure function of role, parent, content, identity, state, theme, box and tier. Nothing else may change it.

**P3. Contour.** The hand-laid edge of the governing design. The content alone chooses it.

**P4. Coat.** One translucent layer with its own contour. From the bottom: projection, rim, body, scumble.

**P5. Role.** One of six. Take the first line that is true.

| | Role | Use it for | Tone |
| --- | --- | --- | --- |
| 1 | ground | what fills the screen: a page, or a desk | ground; the recess when windows lie on it |
| 2 | act | the one main action in view | the accent |
| 3 | float | what covers other things and then goes away: menu, sheet, toast | float |
| 4 | plane | what can be moved, or stays in front while other things scroll: window, pane, player bar | ground |
| 5 | well | what takes input or holds raw material: text input, search, code, empty slot | the ground's tone on a card or float; the card's tone elsewhere |
| 6 | card | everything else that is one thing: story, list, message, quotation, dock tile | card, or its identity's tone |

A second action is not a field; it is a word in press ink. A card does not lie on a card unless the inner one has an identity.

**P6. Identity.** Whom a card speaks for, when that is not the page itself: a source's host, a transcluded document, an app. It is an input to a card, not a role. It chooses the pigment and never the edge.

**P7. Ink.** What is written, named by its job: read, quiet, press, danger, success, and onAct on an act. Each takes its face from [typography.md](../../mobile/docs/typography.md): read is Headline or Reading text, quiet is Label, press and onAct are Action.

**P8. Depth.** There is no lamp, so there is no shadow. Depth is tone, contour, overlap, and a projection that is even on all four sides.

Not fields (the exclusions of the governing design, numbered here):

- **N1.** Full-screen pages. They are the ground.
- **N2.** Withdrawn on 2026-12-24: the three window buttons are dabs of paint (C18).
- **N3.** Progress tracks.
- **N4.** Marks a few points wide: the underline of a chosen word, the selection mark, the caret.
- **N5.** Loading bars that stand for lines of text, and the marks inside a chart.

There is no platform glass exception (the former N6 was retired on 2026-12-24). Menus, sheets and the bar are Rothko fields on every platform — owner, 2026-12-24: *"I want the simplex menu to use Rothko fields on all platforms. And we can have translucent Rothko fields as well (if resources permit ofc)."*

Pictures and video keep their pixels, square and unrounded, inside a card as in a mat. On the landing page the field masks them.

## 2. Computed relationships

Colours are opaque sRGB. L, C, hue and distance are OKLCH and OKLab. Coats are laid over each other in sRGB, as every host does it.

**C1. Content.** Unicode NFC, each run of white space made one space, ends trimmed. It is the first of these that exists: the object's `address@revision`; a picture's digest, or its URL without the query; the accessible name of an input, menu, sheet or bar; a changing container's title; the visible words. It is never a test id, index, time, typed text or role, nor an address with no revision, such as `app:mail`: on a card that is the identity, and anywhere else it is not used. A ground takes no content and no size.

**C2. Seed.** The first 32 bits of the SHA-256 of the content choose the contour. The same bits of the identity, or of the content when there is no identity, choose the pigment: odd is warm, even is cool. A Texture's identity leaves out its revision. Where a host needs one number for both, it hashes one string: identity, line break, content. It never uses XOR, which gives 0 for two equal strings and one seed for two swapped ones.

**C3. Box and brush.** Each side is rounded up to a multiple of 4 points, at least 8. The brush is the generator's `fieldBrush`, the same for every role. A window-sized piece gets half the amplitude and reach.

**C4. Tones.** Four, each at least 0.04 from the other three. That is twice the just noticeable difference in [CSS Color 4](https://www.w3.org/TR/css-color-4/).

- The ground is `paper`. The direction is the side `paper2` is on, if it is at least 0.02 away in lightness; if not, up on a dark ground and down on a light one.
- The card is `paper2`, pushed that way in steps of 0.005 until it stands clear. If it reaches white or black first, the ground moves the other way instead.
- The float is the theme's `fieldElevated` if that stands clear, else the card's tone pushed on. On most light themes it is therefore darker than the page.
- The recess is the ground pushed the other way, or, where there is no room, the float pushed on.
- A coloured tone gains 0.15 of chroma for each 1 of lightness it moves. A grey one stays grey.

**C5. Projection.** The ground with a pigment ground into it, in cylindrical OKLCH: lightness and chroma move toward the pigment, and the hue is the pigment's own. The share starts at 0.40 and rises until the glaze shows by 0.04 on every tone. Cool is `accent`. Warm is the theme's `underpaintingGlow`, else `accent2`. Mixing in OKLab instead turned the teal on Rothko dark into grey mud: `#4e4c45`, where this gives `#005854`.

**C6. Scumble and band.** The scumble is the body's own hue, 0.08 lighter or darker, toward the ground. Its opacity is the greatest hundredth, up to 0.12, at which four overlapped coats stay within 0.03 of the body.

**C7. Inks and act.** [WCAG 2.2](https://www.w3.org/TR/WCAG22/) is the only gate: 4.5:1 for every ink, 3:1 for the act and for focus. Each ink is solved against every body, that body 0.03 lighter and darker, pressed, and under a neighbour's outer glaze. It moves in lightness only, by the least step. Reading ink aims at 7:1; small inks on dark grounds aim at 5.5:1. The act is the accent, moved only as far as it needs to stand 3:1 on every tone with a readable label. APCA is measured as advice and does not ship.

**C8. State.** The contour never changes with state.

| State | Drawing |
| --- | --- |
| hover | a wash of reading ink from 0.06, raised until it shows by 0.02 |
| press | the same from 0.12, raised until it shows by 0.04 |
| focus | the projection gives way to an opaque coat of the act's colour under the body, reaching 3 amplitudes + 2 points past the box; around an act it is reading ink; T1 and T2 add one fainter coat outside it |
| selected | weight and press ink in the words |
| disabled | quiet ink and no projection |

**C9. Identity tone.** The two Rothko themes keep their six curated families. Every other theme gets six neighbours in an arc about its accent's hue (−80, −40, 0, 40, 80 and 180 degrees), every second one 0.03 further from the ground. The tone moves only if it is not 0.04 from its parent. The inks are solved again on it.

**C10. A failing theme.** Nudge first, as above. If a gate still fails, refuse the theme at install and give the solver's reason. Never patch one surface and never fall back in silence.

**C11. Room.** With *a* the brush's amplitude: padding is at least 2*a* + 8 points, rounded up to a multiple of 4, and the gap between two bodies is at least 2⌈2.9*a*⌉. That gives 12 and 10 for a button, 20 and 28 for a large card, 16 and 14 for a window.

**C12. Choice of tier.** Once for the page, from what the host says of itself and never from a device name. T0 if it has no vector paths or no transparency, forced colours are on, updates are not fast, there are 16 greys or fewer, or the reader asks for less transparency. T1 if the host has 4 GB of memory or less (`deviceMemory <= 4`; a browser rounds, so a phone sold with 6 GB says 4), saves data (`connection.saveData === true`), is on a 2G line, or drew late frames: a third of them over 40 ms in three of the first five scrolls a person makes by wheel or finger in one visit, which then holds for a day (a scroll with no wheel or finger in the 1.5 seconds before it is not timed). Otherwise T2. One function makes the slow-host check for every surface ([slow-host.js](../../frontend/src/lib/slow-host.js); the Exact app carries the same text in `app.json`) and marks the page `data-slow`. A slow machine also moves as under Reduce Motion (while reduced motion alone still does not lower the tier); on non-Rothko surfaces `data-slow` drops backdrop blur and large shadows too, whereas Rothko fields already have neither (P8, C13) and keep their T1 veils. Core count, clock and bitness are not asked: the owner's stuttering phone (Galaxy A13, 4 GB) reports eight cores. Note: do not derive T1/T2 from Exact's `gpuTier`, which reports `"low"` on every phone viewport and native mobile device.

**C13. Veil.** A field that lies over other content lets that content show through its paint: every `float`, and a `plane` that content scrolls under (`over`: the bar). `ground`, `card`, `well`, `act` and a window on its desk are never veils; `over` on another role is refused. A veil is thinner paint and nothing else: no blur, no filter, no new hue, only the opacity of coats that exist.

- **Opaque under the words.** The last coat of a veil is its body at opacity 1, inset by *m* = max(0, pad − 2*a*). A `keep` coat wears in by at most 1.52*a* and words stand at least *pad* inside the box (C11), so every word stands on solid paint. No ink depends on what is behind it, the tone and ink rules hold unchanged, and no theme has to fall back. The owner's complaint of 2026-12-23, that the page read through the menu, cannot return.
- **Thin at the margin.** Outside that inset are only the projection, the rim and the body's own outline. They hold no words, so what shows there competes with nothing, as long as it stays weaker than a mark: the solver takes the thinnest body opacity (down to 0.30) at which any two of the theme's tones or inks, seen through it, differ by less than **3:1** (the gate for a mark), at rest and in every state. Across the bundled themes the edge is 0.58 to 0.72 opaque, so 28% to 42% of the page shows. The paint thickens in one step at T2 (half opaque, at *m*/2) and at T1 goes straight to opaque.
- **When.** T2 and T1, where the box has room past its padding (short side over 2 × pad). Opaque at T0, when the reader asks for less transparency, under forced colours, on a grey panel, when `disabled`, and when `focus` (whose opaque coat already sits under the margin).

**C14. Washes (the interior).** Owner, 2026-12-24, first: *"The whole rectangle should be mottled brushes, Rothko-esque ... not a flat fill"*; then, of the 1,500 strokes that were built, on a tile that showed three to five times across a window: too much, *"make them Rothko-like again, with LESS visible brush strokes"*. So the interior is painted, and no stroke and no repeat can be picked out of it.

- **Three pictures, each laid once.** `pigment`, `light` and `dark` ([brush.mjs](../../skills/rothko-surfaces/brush.mjs): 192 by 192, opacity only, under 12 KB each) are stretched over the field and its solid-contour margin (`ceil(2.9 * amp)`). Nothing tiles at any width. `pigment` lies on the box itself and carries the worn margin, where the colour beneath comes through; `light` and `dark` are laid 1.5 times larger and shifted by the seed, so that each content shows another part. That is three elements for a field of any size.
- **Haze, not strokes.** The clouds are broad, level and long, with a breath of dry brush at 0.16 of their weight. From one point of a picture to the next the opacity changes by at most a fifth of its range.
- **Quiet.** `BRUSH_DEPTH = 0.024` in OKLCH lightness either way (0.055 before) and `BRUSH_PIGMENT = 0.15` (0.275 before): well under the 0.04 that parts one role from another (C4). A body over L 0.90 may go 0.030 down, for it has no room above. A body under L 0.06 is lifted by up to 0.075, for a smaller step from black rounds to black.
- **Contrast.** `brushTones` lowers each of the three until every ink keeps its gate on every mixture of them.
- **Where.** At T2, in every field whose short side is at least 40 points, cut along the solid contour (for a veil the innermost solid coat, C13). The two scumbled bands of the governing design are then left out. A field under 60 points has T1's coats, which carry none, and under 40 points no wash either. State washes (C8) and resize ghosts paint none (`brush=false` in Exact). T1, T0, disabled fields and a reader who asks for less transparency keep the flat interior.

**C15. A grid of icons in pages.** Owner, 2026-12-24: Choir Desk is an icon like the others, on a second page of the menu's three by three grid, which swipes like a phone's home screen to reveal more apps; each further repository's desk is one more icon.

- **One field for the grid.** The pages turn inside one `card` (P5). Each icon is a line glyph and a word, not a nested field (even though apps carry identity in P6): nine separate fields would crowd C11's padding and gaps on a phone and compete with the dock's identity cards below, whereas one card costs one field and repaints no contour or brushwork on a swipe.
- **Nothing crosses the paint's edge.** The scroll box clips at the grid's C11 padding (`2a + 8`), inside solid paint, never at the ragged edge or an enclosing veil's translucent margin (C13).
- **Nine to a page**, key pages first, then further apps and repository desks in the order they were added. Every page takes the height of the tallest, so turning one moves nothing below it.
- **Words tell repository desks apart.** Every repository desk shares the desk line-glyph and the grid's inks (`press` for the glyph, `read` for the label; P6/C9 identity tones belong to card bodies, never foreground strokes, and do not survive monochrome or 16-grey surfaces). The label names the repository (`owner/repo` only when two share a name, never a URL or raw address) so sibling desks are told apart by name alone.
- **A mark for each page** (N4), shown when there are two or more pages, each an unrounded bar in a 44 by 44 target. The current page's mark differs in both length and ink (not colour alone) and turns the page by tap, key or screen reader; no page is reached by a swipe alone.

**C16. The painted ground.** Owner, 2026-12-24: *"The background of the entire window should also be a Rothko field, not flat."* P1 stands: the ground has no contour, for its edge is off the screen. At T2 in a colour-field theme it is a canvas a little deeper than the paper (`GROUND_DEEP = 0.03`), with two blocks of paint hung on it, one above the other, their edges dissolving, and the haze of C14 over both. The blocks go at most half the way from the paper to the card's tone and always stop 0.04 short of it, so a card never sinks into them; where paper and card lie closer than that, the blocks stay at the paper's own tone. Every ink keeps its gate on every mixture, because lists write straight on the ground. Four elements: one colour and three pictures. **It is painted once, behind the whole application (and once behind the sign-in page, which covers it), and holds still**: a page or a desk with a ground of its own shows a hard rectangle when it steps back for the menu. T1 and T0 keep the paper as it was. So do the themes that are not colour fields: their page is meant to be plain paper.

**C17. The seam.** Owner, 2026-12-24: the line above the App Dock is *"currently sharp; it should be another blended Rothko field edge"*. Where a list is cut off by something fixed inside the same field, a band of that field's own paint lies over the cut: solid along it, thinning to each side over about 17 points (44 overall) in six ragged coats (0.14, 0.20, 0.30, 0.45, 0.70, 1), two at T1, and the solid one alone at T0. Over a veil (C13) the three full coats stay inside the solid paint, so the band never shows as a bar across the thin margin; the three thin ones reach 10 points into it and soften what is cut there. The coats end one before the other, unevenly. What is fixed lies over the band. No blur, no gradient and no mask. The band takes no room and no pointer.

**C18. Dabs.** Owner, 2026-12-24: the window's controls *"should be in Rothko field style — blended layered dots of paint rather than plain circles"* (this replaces N2). Each is three coats of one pigment (0.22, 0.44, 0.88) and a heart of the same hue at 0.30, a little lighter on a dark window (+0.09) and darker on a light one (-0.07); every coat a softened square with its own unevenness and place ([rothko-dab.ts](../../mobile/AutoradioLab/rothko-dab.ts)); two coats at T1. The pigments are cinnabar, ochre and viridian (hues 26, 82 or 74, 152), moved in lightness until the full coat stands 3:1 on the window; the raw red, yellow and green did not on Daylight. A window behind, and a page that cannot be closed, has the same dabs in quiet ink, and nothing dims them further. A reader who asks for less transparency keeps the dabs: only the window's own opaque paint lies behind them. The target stays 22 by 40, and each has its name and its fixed place, so nothing is told by colour alone.

## 3. Tiers

| | T2 Coats + Washes | T1 Glaze (flat interior) | T0 Print |
| --- | --- | --- | --- |
| Coats on a card | 9 contour coats (4 projection, 4 rim, body) + 3 washes; 40 to 59 points 4 contour coats + 3 washes; under 40 points 4 and none | 4: 2 projection, 1 rim, body (flat interior) | 1: body (flat) |
| Coats on a veil | 11 contour coats (4 projection, 4 rim, outline, 2 inner body) + 3 washes (cut inside the solid margin) | 5: 2 projection, 1 rim, outline, 1 inner body (flat interior) | opaque (1, or 2 on plane / float-on-float) |
| Path data, 340 by 260 | 26.5 KB (+ the shared pictures, under 12 KB each, once) | 9.8 KB | 2.8 KB |
| **Body contour, tones, inks, boxes, words** | **same** | **same** | **same** |

- T2 is the governing design, coat for coat. A field with a short side under 60 points uses T1's coats, because its own lie closer together than the brush is ragged. In the app a veil keeps its tier's coats at any size, for their opacities are solved together, once for the theme; the app has no veil that small.
- Cost of a veil: 11 coats at T2 in place of 13 (it has no scumble) and 5 at T1 in place of 4. The paths do not change while the page scrolls behind them, but the host blends the margin again for each frame of the scroll; that has not been timed on a phone.
- T1 merges coats that lay together, at their joint opacity.
- T0 has no transparency. A window keeps one more coat, in the recess tone (decision 5). It is also what a server sends before any script runs: `serverClip` writes the contour as a CSS polygon that fits any box.
- On a panel of 16 greys every theme uses one fixed palette, two greys between tones. There a card with an identity takes the tone a well would, and its words carry the source's name.
- Under forced colours the reader's palette wins: bodies are `Canvas`, words `CanvasText`, the act `ButtonText`, focus `Highlight`, and the recess coat of planes and floats `CanvasText`. This is specified and not built.

Motion is separate. A change of state may crossfade for up to 120 ms, or not at all at T0 or under reduced motion. Nothing moves at rest. Reduced motion does not lower the tier.

Rules for a renderer, learned from the build:

- Put `opacity` on the path, never `fill-opacity`. With `fill-opacity` WebKit painted a coat in another drawing's fill in 7 of 54 loads; with `opacity`, in 0 of 135.
- In Exact, take contours from one list at the root. Exact refuses a component with its own `resource` under a `for`.

## 4. The six decisions

1. **Six roles.** The desk, window, menu, story, transclusion, dock tile, input and button each reach one line of P5. `desk` differs from `ground` only by a fact the page already knows, that windows lie on it, and a dock tile is no one's idea of a "source", so neither word helps a second model choose.
2. **Small dark inks: the gate is 4.5:1 and the solver aims at 5.5:1.** Over the 11 dark sides the aim raises the weakest small ink from APCA Lc 51 to 60, every theme reaches it, and no ink moves more than 0.15 in lightness.
3. **Padding is 2*a* + 8.** Over 600 contents at each of nine sizes no body dipped inside its box along a side, and no corner wore in by more than 1.52*a*; so 2*a* clears the wear and 8 points are margin, which gives the governing design's 20 on a large card.
4. **Light floats are darker than the page.** A white page leaves nothing whiter: the lighter float stood 0.003 from the page on Signal, Gzhel and Chrome Pastel and vanished at T0, and the darker one stands at least 0.04 off everywhere.
5. **No ring at T0.** A window's extra coat is in the recess tone, so on a desk it cannot be seen, and over another window it is the desk showing between them. In the renders two overlapped windows of one tone read apart, and nothing has a frame. A float needs it only when it lies on another float.
6. **No `--veil` switch; structural `--over` on `plane` only.** Giving an agent a `--veil` toggle turns translucency into a taste call and invites translucent cards or forgotten menus. Every `float` covers other content by P5 and is solved as a veil with no flag; a `plane` is solved as a veil only when other content scrolls beneath it (`--over`, e.g., the bar), while a desktop window on its own ground stays opaque; every other role refuses `--over`.

## 5. Worked examples

`node skills/rothko-surfaces/cli.mjs surface` with these inputs prints these values. The edge is the start of the SHA-256 of the body's path.

| # | Input | Seed | Pigment | Body | Projection | Main ink | Padding | Coats | Edge |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 1 | rothko/dark, card on ground, “Grid storage”, 320x120 | 2160617421 | warm | #560d13 | #704d00 | #f4ece2 | 16 | 13 | e1414fec3eef4b92 |
| 2 | the same as a float on a plane (a veil) | 2160617421 | warm | #6b131a | #704d00 | #f4ece2 | 16 | 11 | e1414fec3eef4b92 |
| 3 | liquid-metal/dark, well on card, “Search this story”, 160x40 | 622866273 | warm | #1c242e | none | #f5f8fa | 12 | 2 | 2890390524d4889d |
| 4 | lantern/light, act on card, “Read”, 70x40 (drawn 72x40) | 2610597125 | warm | #b5470f | #ce9f8d | #ffffff | 12 | 4 | cb4924bdaa46164c |
| 5 | signal/light, plane on ground, “  Letters” and a line break, 688x700 | 188976266 | cool | #ffffff | #96b4f1 | #000000 | 16 | 13 | cab730226d530535 |
| 6 | the same at T0 | 188976266 | cool | #ffffff | none | #000000 | 16 | 2 | cab730226d530535 |
| 7 | gzhel/light, card on card, identity reuters.com, “Turnout passed sixty percent by noon.”, 340x120 | 2482957011 | cool | #d2e2ff | #99b0de | #101e3a | 16 | 13 | d95bcb7c8b5173c5 |
| 8 | rothko/dark, plane `--over` (bar), “Prompt bar”, 352x72 (a veil) | 3549993835 | warm | #3a070b | #704d00 | #f4ece2 | 16 | 11 | 6011ba8b58b534c0 |
| 9 | lantern/light, float (menu, a veil), “Simplex menu”, 340x300 | 3450715621 | warm | #e8d5ba | #ce9f8d | #2b1b0e | 20 | 11 | c18670e64d469450 |

Examples 1 and 2 have the same words, so they have the same edge; the role changed the tone and turned the float into an 11-coat veil. Example 6 dropped eleven coats and kept its edge. Example 8 is a bar over scrolling text and example 9 a menu in a light theme.

    node skills/rothko-surfaces/cli.mjs surface --theme rothko/dark --role card --content "Grid storage" --size 320x120
    node skills/rothko-surfaces/cli.mjs surface --theme rothko/dark --role plane --over --content "Prompt bar" --size 352x72

## 6. Every bundled theme

The phone's 14 theme sides and the web's 10 presets (`web:`), as solved. The inks are at their worst backdrop. "Raw" is how far apart the theme's own `paper` and `paper2` are.

| Theme | Reading ink | Worst other ink | Act, focus | Least tone distance (raw paper to paper2) | Nudged | Refused |
| --- | --- | --- | --- | --- | --- | --- |
| chrome-pastel/light | 9.52 | 4.52 press | 3.78 | 0.040 (0.026) | card, quiet, press, success | no |
| depth/light | 9.96 | 4.50 success | 4.66 | 0.041 (0.021) | card, press, success | no |
| depth/dark | 9.75 | 5.54 danger | 5.50 | 0.040 (0.041) | quiet, press, danger | no |
| gzhel/light | 9.88 | 4.50 danger | 6.00 | 0.041 (0.028) | card, danger, success | no |
| gzhel/dark | 9.24 | 5.50 danger | 6.39 | 0.042 (0.061) | quiet, press, danger | no |
| lantern/light | 9.25 | 4.52 press | 3.78 | 0.041 (0.041) | quiet, press, danger, success | no |
| lantern/dark | 8.67 | 5.52 success | 6.56 | 0.041 (0.044) | quiet, press, danger, success | no |
| liquid-metal/dark | 7.82 | 5.51 danger | 5.97 | 0.040 (0.009) | card, quiet, press, danger, success | no |
| newsprint/light | 10.58 | 4.52 quiet | 4.11 | 0.040 (0.033) | card, quiet, press, danger, success | no |
| newsprint/dark | 9.28 | 5.53 press | 5.58 | 0.042 (0.054) | quiet, press, danger, success | no |
| rothko-daylight/light | 10.05 | 4.51 press | 4.25 | 0.043 (0.089) | press, danger, success | no |
| rothko/dark | 7.93 | 5.53 press | 4.64 | 0.040 (0.072) | quiet, press, danger, success | no |
| signal/light | 12.29 | 4.90 danger | 5.92 | 0.045 (0.045) | none | no |
| signal/dark | 11.55 | 5.60 danger | 10.44 | 0.042 (0.191) | danger | no |
| web:rothko | 7.89 | 5.51 press | 4.69 | 0.040 (0.072) | quiet, press, danger, success | no |
| web:rothko-daylight | 10.05 | 4.51 press | 4.25 | 0.043 (0.089) | press, danger, success | no |
| web:futuristic-noir | 10.89 | 4.52 onAct | 5.34 | 0.041 (0.064) | quiet, press, danger, onAct | no |
| web:carbon-fiber-kintsugi | 9.95 | 5.51 success | 11.75 | 0.044 (0.050) | quiet, danger, success | no |
| web:london-salmon | 9.67 | 4.51 press | 3.49 | 0.042 (0.028) | ground, quiet, press, danger, success, onAct | no |
| web:frutiger-aero | 7.18 | 4.51 press | 3.06 | 0.040 (0.084) | act, quiet, press, danger, success | no |
| web:vector-heart | 10.27 | 4.56 press | 4.43 | 0.040 (0.032) | ground, press, success | no |
| web:liquid-metal | 8.99 | 5.50 danger | 6.90 | 0.040 (0.059) | quiet, press, danger, success | no |
| web:aero-chrome-heart | 9.61 | 4.53 danger | 4.47 | 0.040 (0.083) | press, danger, success | no |
| web:chrome-pastel.hybrid | 9.17 | 4.51 danger | 3.55 | 0.045 (0.055) | quiet, press, danger, success | no |

No bundled theme is refused. The worst reading ink is 7.18:1, the worst other ink 4.50:1, and the worst act or focus mark 3.06:1. Most small inks sit at their limit because the solver moves an ink no further than it must. Without solving, 7 of the 24 would have a card within 0.04 of its page. Of 4,000 random themes that pass today's install gate 3,997 solve, and in 374 of those the reading ink passes 4.5:1 but not 7:1. The other three are refused: their papers are middle tones, on which white itself reaches only 4.23 to 4.46:1 once a body is pressed.

### Veil opacities (C13)

Printed by `node skills/rothko-surfaces/cli.mjs veil`: the opacity at the box edge, and in brackets the strongest contrast that shows through it. Under the words every veil is opaque.

| Theme | Float | Bar plane |
| --- | --- | --- |
| chrome-pastel/light | 0.576 (2.99) | 0.576 (2.90) |
| depth/light | 0.601 (2.97) | 0.589 (2.95) |
| depth/dark | 0.691 (2.98) | 0.691 (2.92) |
| gzhel/light | 0.589 (2.98) | 0.582 (2.96) |
| gzhel/dark | 0.697 (2.96) | 0.697 (2.97) |
| lantern/light | 0.589 (2.99) | 0.582 (2.96) |
| lantern/dark | 0.679 (2.96) | 0.679 (2.96) |
| liquid-metal/dark | 0.691 (2.94) | 0.685 (3.00) |
| newsprint/light | 0.613 (3.00) | 0.607 (2.96) |
| newsprint/dark | 0.691 (2.98) | 0.685 (3.00) |
| rothko-daylight/light | 0.607 (2.97) | 0.625 (2.96) |
| rothko/dark | 0.679 (2.92) | 0.679 (2.96) |
| signal/light | 0.643 (2.93) | 0.631 (2.95) |
| signal/dark | 0.722 (2.97) | 0.710 (3.00) |
| web:rothko | 0.679 (2.96) | 0.679 (2.96) |
| web:rothko-daylight | 0.607 (2.97) | 0.625 (2.96) |
| web:futuristic-noir | 0.710 (2.93) | 0.703 (2.98) |
| web:carbon-fiber-kintsugi | 0.697 (2.95) | 0.691 (3.00) |
| web:london-salmon | 0.582 (3.00) | 0.582 (2.97) |
| web:frutiger-aero | 0.576 (2.76) | 0.576 (2.72) |
| web:vector-heart | 0.595 (2.97) | 0.589 (2.99) |
| web:liquid-metal | 0.691 (2.99) | 0.697 (2.94) |
| web:aero-chrome-heart | 0.607 (2.95) | 0.601 (2.94) |
| web:chrome-pastel.hybrid | 0.582 (2.98) | 0.576 (2.97) |

## 7. What the current code should change

In order of value. None of these files was edited here. Each step ships and reverts alone.

1. **One solver, run when a theme is installed.** Move `solver.mjs` beside the generator, use its tones and inks in `Ground` and on the landing page, and let `broken()` replace the list of pairs in `contrastProblem` (`themes.ts`). This also gives fields to the eight web presets the landing page leaves plain today.
2. **Seeds from content.** Many `Ground` calls pass a test id or a fixed name (`ui.contract`, `launcher.contract`, `chat.contract`, `bar.contract`), and the landing page's key starts with a kind. Pass C1's content, and make a seed equal to the test id fail a gate.
3. **Roles in place of tones, and remove platform glass.** `Ground` takes "card", "paper" or "accent". Sheets and menus (`Layer` in `ui.contract`, `Launcher` in `launcher.contract`) become `float` on every platform (dropping `backgroundMaterial="glass"`), the bar (`BarShell` in `bar.contract`) becomes `plane` with `over` on every platform, windows become `plane`, and the desk's stage takes the recess tone.
4. **Press ink for words.** The raw accent is held only to 3:1 but is also used for words.
5. **Identity alone chooses a source's tone.** `fieldPaint` also shifts it by content, and checks only the reading ink outside Rothko dark. Use C9 and its inks, and let the edge come from the content alone.
6. **Focus as a coat** on every control (C8).
7. **`opacity` in `rothkoMask`**, which still writes `fill-opacity`.
8. **T0 from the server, T1's coats under 60 points**, and T1 when frames are late.
9. **Padding and gaps from C11**, and the projections of a group painted before its bodies.
10. **The web's two Rothko presets carry the phone themes' `field` hints**, so both hosts solve to the same colours.

Three more were made on the implementation branch while this was written, and land before this page: `fieldSeed` no longer uses XOR, `groundTones` mixes in cylindrical OKLCH, and the landing page rounds sizes up to 4 points as the app does.

## 8. Where the ideas come from

Each source was read by one of the two designers and not again for this merge, except that the numbers here were computed afresh.

- Pablo's [Design system foundations for the AI era](https://pastebin.com/raw/m0SM7srx): roles instead of colours, solved text, and rules shipped as a skill. Its elevation shadow and lightness borders are what P8 replaces.
- [Tate Papers 23](https://www.tate.org.uk/research/tate-papers/23/conserving-mark-rothkos-black-on-maroon-1958-the-construction-of-a-representative-sample-and-the-removal-of-graffiti-ink) on *Black on Maroon*: thin glazes, and an undocumented orange layer seen only at the feathered edges. That is the projection, and focus.
- [Oklab](https://bottosson.github.io/posts/oklab/) for distance, [Media Queries 5](https://www.w3.org/TR/mediaqueries-5/) for what a host can say of itself, and [Perrig and Song](https://www.netsec.ethz.ch/publications/papers/validation.pdf) for the limit of shapes made from digests: people notice a change, but a shape is never proof of identity.

## 9. What two models agreed, and what is the owner's to settle

Claude Opus and Gemini Neon each designed a system alone, then read the other's. **Both agreed on:** one tone per field; content for the edge and identity for the pigment; no pill, outline, divider, radius, shadow, bevel or blur; the 0.04 floor; three tiers and no GPU tier; WCAG as the only gate; nudge, then refuse; focus as a coat; cylindrical mixing; an executable solver behind a short skill.

**Signed by Gemini Neon on 2026-12-24.** Neon ran the test suite, `cli.mjs check`, and `cli.mjs page`, inspected headless Chrome renders of `rothko/dark`, `rothko-daylight/light`, `signal/light`, `liquid-metal/dark`, `newsprint/dark`, `lantern/light` and the 16-grey panel at T2, T1 and T0, audited the solver against 500 random user themes and Choir's existing contracts (`ground.contract`, `desk-stage.contract`, `ui.contract`, `app-dock.contract`, `paper.contract`, `field-surface.js`), and agreed on the six roles, the C9 arc, the T0 recess coat, the 2.9-amplitude gap / `2a + 8` padding floor, and the 5.5:1 dark small-ink aim. Three defects found in the sign-off pass were fixed directly with tests: (1) `surface()` now passes `windows` to `toneOf` when solving an identity card on a desk ground (`rothko-daylight/light` dock tiles previously fell to `0.0189` OKLab from desk recess); (2) `solve()` and `surface()` now compute hover/press washes and pressed-body ink contrast against the solved reading ink `s.ink.read.hex` rather than raw `t.fg` (previously 101 regular and 423 identity pressed-state pairs across 500 random themes dipped below 4.5:1 when `fg` was nudged); (3) C1 and `SKILL.md` were tightened for menus, sheets, bars, grounds, revisionless identities, and second actions.

**Signed by Claude Opus on 2026-12-24.** Opus wrote the merge, then checked Neon's three fixes against the text before them. (1) and (2) reproduce there with the same numbers and are gone here, and no bundled theme's solved colours and no worked example moved. Opus added three corrections. Two reading inks could each ask for the other, so in one random theme of 4,000 the danger ink was solved for one wash and lay on another at 4.498:1; the inks are now measured over the wash that is painted, with a test. The count of random themes in section 6 was out of date. And `SKILL.md` now says that a dock tile on a desk needs `--windows` too, without which fix (1) does not reach it. **Claude Opus and Gemini Neon both sign this text.** Neon then read the three corrections, ran the solver tests and 2,000 more random themes, and signed the text with them.

**Blind role-choice test (2026-12-24).** Opus's key, Gemini Neon, Claude Sonnet 5.6 and DeepSeek v4.1 Flash chose the same role in ten of ten briefs. Every printed seed, body, ink and edge was the same except one (Sonnet used a menu's words, not its accessible name, as content), and DeepSeek did not print brief 1's values. The wording fixes in `SKILL.md` address those gaps.

**Veil amendment (C13, and N6 removed; 2026-12-24).** Gemini Neon drafted it: thin paint everywhere, 3% to 5% of the page showing under the words and 14% to 18% at the edge, with ten light menus falling back to opaque. Claude Opus objected from the renders: letters behind the menu could still be read on Rothko Daylight at 5%, against the rule's own claim, while the edge was too solid to look translucent, and ten themes got nothing. The revision is above: solid under the words, two to three times as much of the page at the margin, the same rule in every theme. Gemini Neon reviewed the revision, verified Opus's renders against the earlier ones, stressed small fields, extreme aspect ratios, `hover`/`press`/`focus` states, float-on-float and random themes, and fixed three edge-case faults directly with tests: (1) a focused veil is now opaque at the body outline so C8's opaque focus coat stays outside the box instead of bleeding across the inner margin; (2) a field whose short side is at most `2 × pad` stays opaque instead of passing an inverted or empty inset box to `rothkoContour`; (3) `solveVeil` now steps over integers to avoid floating-point drift skipping `0.30` and computes worst contrast via `relativeLuminance` (cutting the solver test suite from 37 s to 12 s). **Claude Opus and Gemini Neon both sign the veil amendment on 2026-12-24.**

**Brushwork amendment (C14; 2026-12-24).** Owner feedback on the `mv.png` veil renders asked for mottled painterly brushwork across the whole interior at full resources, reserving flat interiors for low-resource tiers. Claude Opus 5.6 designed and implemented the three toroidal opacity-only brush coats (`brush.mjs`), contrast-preserving tint solver (`rothko-brush.ts`, `frontend/src/lib/surface/brush.js`), and initial WebKit/Chromium renders. Gemini 4 Neon audited the branch after Opus hit a usage limit, fixed two faults — Exact Web's `navigator` Proxy hiding `deviceMemory` and `saveData` (bridged that day by `window.choirWeb.nav()`, since replaced by `slow()`, C12) and brush tile placement stopping short of the solid-contour margin — added the live `matchMedia` reduced-transparency listener on the landing page, fixed Seat 1 DeepSeek review findings (explicit `brush: bool` prop removing the `body != under` skip on standalone fields while passing `brush=false` on low-opacity overlay washes and resize ghosts, `g.tiles.length > 0` guard preventing empty stroke containers on `<40` pt fields, and `brushTried` single-ask guard preventing eviction/re-ask churn past 200 keys), added real B7 theme-switch tests, and authored this C14 prose and `solver.mjs` integration. Claude Opus then read the prose against its code and the CI run and agrees with it (the late-frame rule of T1, then only written, was built the same day: C12). **Claude Opus and Gemini Neon both sign C14 on 2026-12-24.**

**Softer washes, painted ground, seam and dabs (C14 amended, C16, C17, C18; 2026-12-24).** The owner saw C14's first form live and asked for less stroke, a painted ground, no sharp line over the dock and painted window buttons. Claude Opus and Gemini Neon each designed the four alone, from the owner's two pictures, before seeing the other's. Both came to one picture per field with no tile, haze in place of strokes, about half the depth, a painted ground at T2 only, a seam of ragged coats and dabs of four coats. Taken from Neon: the reading of the paintings below, the shape of the dabs and their solved pigments, the lift near black, and fewer coats of seam and dab at T1. Taken from Opus: the picture stretched to the field with the worn margin in it, the two hung blocks, the seam that thins to both sides, and the ground painted once behind everything. Neon then held its signature on the merged build for four faults it saw in the renders, all corrected the same day: the seam ran across the thin margin of the menu as a bar with cut ends, the outer coats of the dabs could not be seen on a dark window, the dab of a page that cannot be closed was dimmed twice, and the app did not follow the rule for fields under 60 points. **Claude Opus and Gemini Neon both sign C14, C16, C17 and C18 on 2026-12-24.** The owner has not seen them yet.

What the paintings do, as Neon read them from museum and conservation texts: broad decorators' brushes and thin layers over a stained canvas ([Tate Papers 23](https://www.tate.org.uk/research/tate-papers/23/conserving-mark-rothkos-black-on-maroon-1958-the-construction-of-a-representative-sample-and-the-removal-of-graffiti-ink)); long level passes, and blocks that float inside a margin of ground ([No. 10, MoMA](https://www.moma.org/collection/works/79812)). The numbers above are ours, chosen by eye from renders; none was measured on a painting.

**The owner's to settle:**

1. The look itself (including the veil over text). The owner has not seen it.
2. Light menus darker than the page (decision 4). They are always visible and heavier than a white menu.
3. The neighbours' colours in ordinary themes. A theme with one hue gains greens and pinks beside it.
4. Whether 0.04 is enough outdoors, on a phone.
5. Whether the scumble earns its four coats of thirteen. It is quiet by design.

*(Former point 6 — whether the iPhone's glass menu stays — was settled by the owner on 2026-12-24: menus, sheets and the bar are Rothko fields on every platform.)*

## 10. What is not proved

- Nothing ran on a phone, in Exact's native drawing, on real e-ink, under forced colours, or with reduced motion or transparency. The grey panel is an emulated palette on a normal screen. The veil has not been timed on a phone, nor judged over photographs or video, which can be stronger than any tone or ink of the theme.
- `SKILL.md` has not been given to fresh models since `--over` was added.
- The wording changes to `SKILL.md` after the 10-brief blind test (four models agreed on 10 of 10 roles, with one content divergence on a menu) have not been re-run on a fresh blind set.
- The rule for late frames is built and tested, and has not been seen to choose T1 on a real phone.
- At T1 the projection's inner coat reads as a soft band, closer to an outline than T2's. It was judged acceptable by eye, by one designer.
- A window's projection fades words that lie just outside its edge in the window behind. The inks are solved for a neighbour's two outer coats, not for all four.
- Six neighbours serve all sources, so two sources can share a tone; their words must name them. In Rothko Daylight's own families two are only 0.025 apart. On pure black the scumble cannot be seen.
- Near black, 0.04 is thin to the eye. In Newsprint dark at T0 a window (`#0e0e0e`) on its desk (`#060606`) can only just be seen, and danger and press ink look alike there. A larger floor under a lightness of 0.2 is the likely repair; it was not tried.
- The act and focus are held to 3:1 against the four tones, not against a source's tone.
- 0.04, 0.03 and 60 points come from a just noticeable difference and from looking, not from a study of readers. Colour-blind readers were not simulated.
