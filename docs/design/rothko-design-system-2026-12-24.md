# The Rothko design system: one surface, every theme, every machine (designer "opus")

Standing: undecided | kind: wanted | settled-by: the owner choosing between, or converging, the two independent proposals of 2026-12-24 | note: proposal by designer "opus"; it builds on the governing [Rothko field design](rothko-field-visual-surface-2026-12-21.md) and does not replace it

Choir draws every filled rectangle as a Rothko field. The field already has a design for its contour and its paint. This document adds what a system needs around it: which field to use where, how its colours are worked out from any theme, how it gets simpler on weaker machines without becoming something else, and rules an agent can follow without taste.

The rules exist as code, so that a sentence that could be read two ways has one meaning:

- [solver.mjs](../../skills/rothko-surfaces/solver.mjs) is the reference for every computed relationship below. It uses the repository's own contour generator.
- [cli.mjs](../../skills/rothko-surfaces/cli.mjs) answers questions about one surface or one theme, and checks every theme.
- [SKILL.md](../../skills/rothko-surfaces/SKILL.md) is what an agent reads.
- [The prototype page](rothko-design-system-prototype-2026-12-24.html) shows all four tiers side by side in every theme. Open it from disk; add `?theme=rothko/dark` to choose a theme.

Nothing on Choir's product surfaces uses the solver yet.

## 1. The model in ten lines

1. A surface is a pure function of its content, role, parent, state, theme, box and tier. Nothing else may change it.
2. The content's digest chooses the hand: the contour, and which of the theme's two pigments glows beneath it.
3. The role chooses the tone: ground, desk, plane, card, well, float or act.
4. The theme supplies eight colours. All other colours are computed from them.
5. Two surfaces that must read as two differ by at least 0.04 in OKLab, which is two just noticeable differences.
6. Depth is tone, contour, projection and overlap. There is no light source, so there is no shadow.
7. Paint inside a body strays at most 0.03 from the body's colour, and each ink is solved against that whole band.
8. Focus is an underpainting that shows around the body. Hover and press are washes of ink.
9. Tiers T3 to T0 remove coats from the outside in and never move the body's contour, its tone or its words.
10. If the check fails for a theme, the theme is refused with a reason. No surface patches it by hand.

## 2. What the research says

### 2.1 Systems for agents

The starting source is Pablo's (@semantic_mess) [Design system foundations for the AI era](https://pastebin.com/raw/m0SM7srx). Three ideas carry over. Surfaces are named by role, not by colour. Text colours are solved against every fill they can land on, at 7:1 and 4.5:1. The rules ship as a skill, because agents otherwise copy whatever old pattern they find. Two ideas do not carry over: its five-layer elevation shadow and its borders made of lightness steps. Section 3 replaces them.

- Google's [DESIGN.md](https://github.com/google-labs-code/design.md) makes tokens normative and prose explanatory, and it can be linted. This proposal goes one step further: the normative part runs.
- [Atlassian's test](https://www.atlassian.com/blog/how-we-build/atlassians-design-md-is-here-what-we-learned-testing-portable-design-context-in-practice) found that DESIGN.md alone used about 92% more tokens and varied about 2.7 times as much. Their tool and skill route reached about 80% where DESIGN.md reached about 30% and no context about 5%. It is one vendor's test and they call it inconclusive. It still favours a short skill plus a command to ask over a long document.
- [shadcn's skill](https://github.com/shadcn-ui/ui/blob/main/skills/shadcn/SKILL.md) uses a few rules that are always enforced, each with a wrong and a right example. Our skill has that shape.
- The [DTCG token format](https://www.designtokens.org/tr/drafts/format/) was still marked as a preview not to be implemented when read. Choir's theme files should stay the source; an export can come later.

### 2.2 Computed colour and contrast

- [Oklab](https://bottosson.github.io/posts/oklab/) gives distances that roughly follow sight. [CSS Color 4](https://www.w3.org/TR/css-color-4/) takes 0.02 as one just noticeable difference in it, and gives the gamut mapping. The tone floor in C4 is two of these.
- [WCAG 2.2](https://www.w3.org/TR/WCAG22/) is the gate: 4.5:1 for text, 3:1 for the marks that identify a control or its focus. The [WCAG 3 draft](https://www.w3.org/TR/wcag-3.0/) has not chosen a contrast algorithm.
- [APCA](https://github.com/Myndex/SAPC-APCA) argues that the WCAG 2 formula overstates contrast between dark colours. That matters here, since two themes are dark red and near black. Its licence is restrictive, so it is measured as advice and its code is not shipped.
- The CSS function [contrast-color()](https://www.w3.org/TR/css-color-5/) picks black or white. [WebKit's own notes](https://webkit.org/blog/16929/contrast-color/) say that does not guarantee enough contrast on mid-tones. We need themed inks over several backdrops, so we solve them.
- [Radix](https://www.radix-ui.com/colors/docs/palette-composition/understanding-the-scale) assigns each step of a scale to a job, [Leonardo](https://github.com/adobe/leonardo) generates colours from target contrast, and [Material](https://m3.material.io/blog/science-of-color-design) derives roles from a source colour. All support the same choice: publish the relationship and compute the value.

### 2.3 Rothko's practice

- [Tate Papers 23](https://www.tate.org.uk/research/tate-papers/23/conserving-mark-rothkos-black-on-maroon-1958-the-construction-of-a-representative-sample-and-the-removal-of-graffiti-ink) describes *Black on Maroon* (1958) as very thin layers, worked wet on wet, with egg and dammar glazes. The conservators also found an orange layer nobody had documented, at the feathered edges of the black form. That is our projection: a second pigment beneath the form, seen only where the form thins out.
- The [National Gallery of Art essay, carried by PBS](https://www.pbs.org/wnet/americanmasters/essay-from-the-national-gallery-of-art/11846), describes several thin layers of varied transparency through which the background shows. Feathery strokes blur the edges into "soft hovering forms". It finds "no traditional effect of perspective, but a suggestion of shallow space". This is the owner's "floating projection" in a curator's words.
- A caution. Rothko told Selden Rodman that he was not interested in relationships of colour or form ([Wikiquote](https://en.wikiquote.org/wiki/Mark_Rothko), a secondary source). We borrow a way of making an edge. We should not claim his meaning, and paint that serves no role should go.

Edges matter more than fills for perception as well: in the Craik-O'Brien-Cornsweet effect, treated in [Adelson's chapter on lightness](https://www.cnbc.cmu.edu/~tai/cp_papers/lightness_perception.pdf), the profile of an edge changes how light the areas on both sides look. So when a machine can afford little, the edge is the last thing to give up.

### 2.4 Form derived from content

[Perrig and Song's Hash Visualization](https://www.netsec.ethz.ch/publications/papers/validation.pdf) and the [analysis of the SSH "drunken bishop"](http://www.dirk-loss.de/sshvis/drunken_bishop.pdf) show both the use and the limit of pictures made from digests. People notice a change; an attacker can search for a near match. So a contour is a familiar face and never a proof of identity.

### 2.5 Progressive rendering

[Media Queries 5](https://www.w3.org/TR/mediaqueries-5/) names what a page can ask about its machine: how fast it updates, whether it is monochrome, and whether the reader wants less motion, less transparency, less data or forced colours. C12 uses those facts and never a device name. Browsers also cap the number of live WebGL contexts and drop the oldest (a WebKit change of 2016 put the limit near 16; seen only in a search result), so T3 has one context per page and never one per field.

### 2.6 What could not be opened

MoMA's pages and the National Gallery of Art's own pages (403), a Harvard Art Museums page, a Tate room guide and a Tate Etc. page (404), *Nature* 456447a and Springer s40494-022-00770-x (503), and one node of the CMU validation notes (connection failed). A well-known Rothko remark about pictures that expand and contract could not be traced to a primary source and is not used.

## 3. What replaces elevation

A shadow says that a plate floats above a plane under a lamp. That is the fake depth the owner rejects. But a shadow also does four real jobs, and each needs a new owner:

| Job of a shadow | What does it here |
| --- | --- |
| Say that this is a separate thing | tone: at least 0.04 from its parent (C4), and its own contour |
| Say what is on top | overlap: the upper body is opaque, and its projection stains what lies under it |
| Say how far it has come forward | reach: the projection of a plane or float carries 1.5 times as far as a card's (C6) |
| Keep a white sheet visible on white | the desk tone behind planes, and one opaque coat of glaze at T0 |

The projection is not a shadow under another name. It is a pigment rather than a darkening. It is even on all four sides, with no offset. Its colour comes from the theme and the content rather than from a lamp. On a dark ground it is often lighter than the ground.

One result was found by looking. A plane laid on its own colour with only a thin projection looks like an outlined box, and outlines are banned. This is why `desk` exists.

## 4. Primitives

| # | Primitive | Definition | Reason |
| --- | --- | --- | --- |
| P1 | Ground | The page's own plane. Its edge is off the screen, so it has no contour. The desk is the ground that windows lie on. | A full screen is not a rectangle anyone sees. |
| P2 | Field | (content, role, parent, state, theme, box, tier) to a drawing. The only filled shape. | Equal inputs give equal surfaces, whoever wrote the code. |
| P3 | Contour | The hand-laid edge of the governing design, from the content's seed. | The owner: "the particular irregularity is a function of the content within it." |
| P4 | Coat | One translucent layer with its own contour. From the bottom: projection, rim, body, scumble. | Edges that never coincide make a soft limit without a blur. |
| P5 | Role | One of the seven in the table below. | An agent chooses a job; the job chooses the paint. |
| P6 | Pigment | The theme's accent (cool) or second accent (warm), used in projections and scumble. Source identity, danger and success are also pigments. | "The multiple colors come from neighboring color fields." |
| P7 | Ink | What is written: read, quiet, press, danger, success, onAct. | Inks are solved; they are never picked. |
| P8 | Breath | The space inside and between fields (C13). | Fields need room for their projections to meet. |
| P9 | Motion | A change of state or content, then rest. | Paint dries. |

Roles:

| Role | Use it for | Body | Projection |
| --- | --- | --- | --- |
| ground | a full page | `paper` | none |
| desk | what windows lie on | one tone further back | none |
| plane | a window, a pane that can overlap another | ground | reach 1.5 |
| card | one thing among others: a story, a list, a message | card | reach 1 |
| well | a place that takes something: input, search, code, an empty slot | card tone on a ground or plane, ground tone elsewhere | none; it is a place left bare |
| float | what covers other things for a moment: menu, sheet, toast | float | reach 1.5 |
| act | the one main action in view | accent | reach 1 |

Choosing: use the first line that is true. It fills the screen: ground. Windows lie on it: desk. It is the main action: act. It covers content and goes away: float. It can be moved or stacked: plane. It receives input or shows raw material: well. Otherwise: card.

A second action is not a field. It is press ink on its parent.

## 5. Computed relationships

Colours are opaque sRGB hex. L, C and distance are OKLab or OKLCH. Mixing by opacity is done in sRGB, as every host does it.

**C1. Canonical content.** Unicode NFC, each run of white space made one space, ends trimmed. The content is the first of these that exists:

1. the object's address and revision, `address@revision`;
2. for a picture, the asset's digest, or its URL without the query;
3. for an input, its accessible name, never what is typed;
4. for a container whose rows change, its title or accessible name;
5. the visible words.

Never a test id, index, time, random number, role, theme, tier, state or size. *Reason:* an edge that changes when nothing was said is noise, and one that never changes says nothing. An edge that followed typing would leak the text and distract from it.

**C2. Seed.** The first 32 bits, big endian, of the SHA-256 of C1's text. The lowest bit chooses the pigment: 1 is warm, 0 is cool.

**C3. Box and brush.** Each side is rounded up to a multiple of 4 points, at least 8. With m the shorter side, amp = clamp(0.028 m, 1.5, 4.8) and reach = clamp(0.11 m, 5, 22). *Reason:* hands do not scale with the paper, and a layout that shifts by a point must not redraw.

**C4. Tones.** Ground is `paper`. The direction is the sign of L(`paper2`) − L(`paper`); if they differ by less than 0.005, it is up when the ground's L is under 0.5 and down otherwise.

- Card is `paper2`, pushed in that direction by steps of 0.005 until it stands 0.04 from the ground. If it leaves the range first, the card stays and the ground moves the other way.
- Float is the theme's `fieldElevated` when that stands 0.04 from ground and card. Otherwise it is the card pushed on, and failing that the ground pushed the other way.
- Desk is the ground pushed away from the card, or failing that the float pushed on, until it stands 0.04 from the other three.
- A coloured tone (C of 0.01 or more) gains 0.15 of chroma per unit of lightness moved. A grey one stays grey.
- If the reading ink then falls under 4.5:1, solve again with the float on the ground's other side, and keep the better result.

*Reason:* five of the fourteen bundled theme sides have a card closer than 0.04 to the page, and one is at 0.009, less than half of what the eye can notice.

**C5. Body.** The table of roles above. A nested card on a card is a mistake; use space or a well.

**C6. Projection.** Its colour is the ground mixed with the pigment in OKLab. The share of pigment starts at 0.40 and rises by 0.02 until all the coats together (opacity 0.395) change every tone by at least 0.04. It is even on all sides.

**C7. The band.** Any paint inside the box stays within 0.03 of the body, at every tier. The scumble's opacity is the greatest hundredth, up to 0.12, at which four overlapped coats obey this.

**C8. State.**

| State | Drawing |
| --- | --- |
| hover | a wash of reading ink over the body at 0.06, raised until it shows by 0.02 |
| press | the same at 0.12, raised until it shows by 0.04 |
| focus | C10 |
| disabled | quiet ink, no projection |
| selected | weight and press ink in the words, not another fill |

The contour never changes with state.

**C9. Inks and the act.** Every ink is solved on every tone, on the tone 0.03 lighter and darker, on the pressed tone, and under a neighbour's outer glaze (opacity 0.17). It moves in lightness only, by the least step that works. Reading ink aims at 7:1 and all other inks at 4.5:1. The act's body is the accent, moved only as far as it must be to stand 3:1 on every tone with a label at 4.5:1. The label keeps the theme's own light or dark side when the accent can meet it by moving 0.10 or less.

**C9b. Source fields.** A field that carries another story's identity keeps the body its identity chose, moved in lightness only if it is within 0.04 of its parent. Its inks are the theme's, solved again on that body.

**C10. Focus.** The projection is replaced by an opaque coat of the act's colour that reaches 3 amp + 2 points past the box. Around an act it is reading ink. T1 and up add one fainter coat outside it. *Reason:* this is the orange layer beneath the black form, and it gives a solid 3:1 mark without an outline.

**C11. Tiers.** Section 6.

**C12. Choice of tier.** Computed once for the page, never per field:

- T0 if the host has no vector paths or no transparency, forced colours are on, updates are not fast, there are 16 greys or fewer, or the reader asks for less transparency;
- otherwise T1 if the reader asks for less data;
- otherwise T3 if the host has a working GPU surface;
- otherwise T2.

A host that misses its frame budget moves down one tier and stays there for the visit. That last sentence is a rule, not something the prototype does.

**C13. Breath.** Between two fields the gap is at least 2⌈2.7 amp⌉, which is 26 points for large fields and 10 for small ones; use the larger of the two fields' values. Bodies then never touch. A gap of up to twice the reach lets projections meet, which is the intended look. Padding is at least the reach rounded up to a multiple of 4: 24 points for a large field and 8 for a small one. *Evidence:* over 120 contents at each of seven sizes, no body went more than 12.7 points past its box, or 4.2 on the smallest. The padding figure is a proposal that has not been tested.

## 6. Tiers

| | T3 Medium | T2 Coats | T1 Glaze | T0 Print |
| --- | --- | --- | --- | --- |
| Drawn with | one GPU surface for the page | filled vector paths | filled vector paths | one path, or CSS `clip-path` |
| Coats on a card | 13, feathered | 13 | 4 | 1 |
| Projection | 4 coats | 4 coats | 2 coats | none; planes and floats keep one opaque coat |
| Rim | 4 coats | 4 coats | 1 coat | none |
| Scumble | yes | yes | no | no |
| Cloth grain, continuous across fields | yes | no | no | no |
| Path data, 340 by 260 | as T2 | 26.8 KB | 9.7 KB | 2.8 KB |
| **Body contour, tones, inks, layout** | **same** | **same** | **same** | **same** |

What each step down drops: T3 to T2 loses the softened edges and the grain. T2 to T1 merges coats that lay together, using their combined opacity. T1 to T0 loses transparency.

**The invariant.** At every tier the body has the same contour, down to the byte; tones keep the same order and stand at least 0.04 apart; inks keep their contrast; and boxes and text do not move. A person who learned a story's shape on a phone knows it on paper.

Two palettes replace the theme and so bend the middle part. On a 16-grey panel the roles stay apart but no longer follow the theme's light or dark order. Under forced colours the reader's own few colours win: bodies share `Canvas`, so ordinary cards are told apart only by space and headings, and only act and focus keep a colour. Contour, words and layout survive both.

T2 is the governing design and is the canon. T3 may add only what stays in the band. A field whose short side is under 60 points uses T1's coats at T2 and T3, because its brush is too fine for more coats to be seen apart.

Motion is a separate axis: M0 is still, M1 crossfades states, and M2 lets paint settle for at most 2.4 seconds after the content changes, then stops. Nothing moves while nothing happens. T0 is always M0, T1 and T2 are M1, T3 is M2. Reduced motion gives M0 at any tier and changes nothing else, so it costs no richness.

| Situation | Tier and motion |
| --- | --- |
| Full GPU | T3, M2 |
| Lower GPU, or no WebGL | T2, M1 |
| Data saver | T1, M1 |
| Reduced motion | same tier, M0 |
| Reduced transparency | T0, M0 |
| Server rendering, before any script | T0 by `serverClip`, which needs no size; then the machine's tier |
| E-ink | T0, M0, with the palette below |
| Forced colours | T0, M0: bodies `Canvas`, words `CanvasText`, act `ButtonText` with a `ButtonFace` label, focus `Highlight` (specified, not built) |

A 16-grey panel cannot show a theme's subtle tones, so every theme uses one palette there: ground #ffffff, card #dddddd, float #bbbbbb, desk #999999, projection #555555, act and reading ink #000000, quiet ink #333333, label #ffffff.

Server rendering writes the contour as a CSS polygon whose points are held to each corner with `min()` and `max()`, so it fits any box without knowing its size.

## 7. Worked examples

From the repository root, `bun skills/rothko-surfaces/cli.mjs surface` with these inputs must print these values.

| # | Theme | Role on parent | Content | Box | Seed | Pigment | Body | Projection | Main ink | Coats | Body digest |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 1 | rothko dark | card on ground | Grid storage | 320x120 | 2160617421 | warm | #560d13 | #7d4f34 | #f4ece2 | 13 | e1414fec3eef4b92 |
| 2 | lantern light | act on card | Read | 70x40, drawn 72x40 | 2610597125 | warm | #b5470f | #cba18a | #ffffff | 4 | cb4924bdaa46164c |
| 3 | liquid-metal dark | well on card | Search this story | 160x40 | 622866273 | warm | #1c242e | none | #f5f8fa | 2 | 2890390524d4889d |
| 4 | signal light | plane on desk | "  Letters" and a line break, so "Letters" | 688x700 | 188976266 | cool | #ffffff | #96b4f1 | #000000 | 13 | 3949ee718ee7c567 |
| 4b | the same at T0 | | | | 188976266 | cool | #ffffff | #bac6de | #000000 | 2 | 3949ee718ee7c567 |
| 5 | rothko dark | float on plane | Grid storage | 320x120 | 2160617421 | warm | #6b131a | #7d4f34 | #f4ece2 | 13 | e1414fec3eef4b92 |

Examples 1 and 5 have the same words, so they have the same edge; the role changed only the tone. Example 4b dropped eleven coats and kept its edge. Example 1 in full:

    bun skills/rothko-surfaces/cli.mjs surface --theme rothko --scheme dark --role card --on ground --content "Grid storage" --size 320x120

## 8. What was measured

`bun skills/rothko-surfaces/cli.mjs check 4000` solves the 14 bundled theme sides, the 10 web presets and 4,000 random themes that pass today's install gate.

| Measure, worst case | Bundled | Web presets | Needed |
| --- | --- | --- | --- |
| Reading ink | 7.93 (rothko dark) | 7.18 (frutiger-aero) | 7 |
| Every other ink | 4.50 (several, such as gzhel light danger) | 4.51 | 4.5 |
| Act and focus against any tone | 3.78 (chrome-pastel light, lantern light) | 3.06 (frutiger-aero) | 3 |
| Projection against any tone, OKLab | 0.041 | 0.041 | 0.04 |

"Every other ink" sits at its limit because the solver moves an ink no further than it must. These are worst cases over the band, the pressed body and a neighbour's glaze. On the plain body the contrast is higher.

- **Random themes.** 3,999 of 4,000 solve. In 282 the reading ink reaches 4.5:1 but not 7:1. The one failure reaches 4.44 and should be refused at install.
- **APCA, advice only, bundled themes, on the plain ground, card, float and act.** Worst reading ink is Lc 80 (lantern light), quiet 52 (newsprint dark), press 51 (depth dark, rounded), act label 49 (depth dark). Reading ink falls short of the Lc 90 that APCA prefers for body text in 8 of 14 sides. The small coloured inks on dark themes are the weakest point, although they pass WCAG 2.2.
- **Pixels.** On cards, wells and acts without words, in all 14 sides, the farthest pixel from the body was 0, 0, 0.019 and 0.022 for T0 to T3 in Chromium, and 0, 0, 0.018 and 0.022 in WebKit. The limit is 0.03.
- **Contour.** The body path was identical to the repository's `rothkoGround` at seven sizes, for 120 contents each. The focus band was never thinner than 2.9 points.
- **Server clip.** In 20 cases at five sizes, in both engines, it overlapped the drawn body by 0.980 to 0.999, with no pixel missing inside the box. The CSS is 21 KB, or 2.3 KB compressed, for the longest shape.
- **Source fields.** On 300 identities in all 14 sides, C9b left no ink unsolved: reading 4.62 or better, quiet and press 4.50 or better. Without it, the theme's quiet ink falls to 2.47 and its accent to 2.04.
- **By eye.** Screenshots of the prototype were read in Chromium or WebKit for Rothko dark and Daylight, Gzhel light, Lantern light, Newsprint light, Signal light and dark, Liquid Metal dark, and the e-ink panel. The four tiers read as one surface.

## 9. Conflicts with today's code, as proposals

These files belong to the orchestrator. None was edited.

| # | Today | Proposal |
| --- | --- | --- |
| N1 | Many `Ground` seeds are test ids or fixed names (`ui.contract`, `launcher.contract`, `chat-surface`, the bar, every well). Their edges say nothing about content. | Pass the content of C1. Make a seed that equals the test id a gate failure. |
| N2 | `fieldSeed` XORs the content's digest with the identity's. If the two are equal the seed is 0, so all such fields share one edge; swapping the two gives the same seed. | Hash one string: identity, a line break, content. |
| N3 | A card's body is exactly `paper2`. Five bundled sides are then under 0.04 from the page. | Use the solved card tone (C4). This amends section 4 of the governing design. |
| N4 | Sheets and menus use the page's tone, and windows lie on their own colour. | Sheets and menus become `float`; windows lie on `desk`. |
| N5 | The theme gate accepts the accent at 3:1, but the accent is also used for 15 point words. On Lantern light it has 4.30 on `paper2`. | Use solved press ink for words. Keep the raw accent for the act's body. |
| N6 | The theme's quiet ink and accent are not checked on source fields. | C9b, or allow only the reading ink there. |
| N7 | The app rounds boxes up to 4 points; the landing page rounds by 2 and 8. The same words get two edges. | One bucket (C3). |
| N8 | Scumble opacity is a fixed 0.10 or 0.12. On Rothko cards it moves the colour about 0.008, which nobody can see. | Solve it (C7), or drop the scumble there and save the coats. |
| N9 | Small fields carry the full stack of coats. | T1's coats under 60 points. |
| N10 | A later sibling's projection can lie over an earlier sibling's body. | Paint all projections of a group before its bodies, or rely on the 0.17 term of C9. |
| N11 | The landing page paints fields only in the two Rothko themes. | `solveTheme` gives all ten presets a full palette. |
| N12 | An installed theme is judged by a list of pairs. | Run `solveTheme` at install, store the result, and refuse with the solver's reason. |

If the owner accepts this, the solver moves to one shared place that both the web and Exact import, and the copy under `skills/` goes.

## 10. Prototype and validation plan

Each step ships alone and can be reverted alone. Before it lands, each enters a claim in `docs/calibration/claims/`.

| Step | Surface | What changes | Accepted when |
| --- | --- | --- | --- |
| 1 | Shared code | solver beside the generator; N2, N3, N7 | the check passes in CI for every theme; the examples in section 7 are tests |
| 2 | Landing page | T0 from the server, then T2; N11 | with scripts off it shows the same edges; no layout shift when the tier rises; all ten presets pass |
| 3 | Exact Web | roles and content seeds in `Ground`; desk, float, focus; N1, N4, N5 | a scan finds no seed that is a test id; keyboard focus is visible on every control in every theme |
| 4 | Autopaper | each story is a card keyed by address and revision; source fields solved; N6 | the same story has the same edge on the landing page, in the paper and in the reader; a revision changes it |
| 5 | Autoradio on iPhone and Android | the same `Ground` at T2; T1 if frames are missed | the lead's device build holds its frame rate on a long list; the owner's phone is the last word |
| 6 | E-ink | T0 with the grey palette on a Kobo | seven roles can be named from a photograph |
| 7 | T3 | the GPU medium on the landing page's first screen only | the owner prefers it to T2 side by side, and it costs no missed frames; otherwise delete T3 |

**Test for the agent rules.** Give two different models the skill and ten briefs, each with content, parent and theme. Compare role, content key and printed values. The target is ten of ten on values and at least nine of ten on role. Rewrite any rule that splits them.

**Test for the eye.** Show the same screen at two tiers and ask which story is which, and what is on top. The invariant holds if tier makes no difference.

## 11. What is not proved

- Nothing here ran on a phone, in Exact's native drawing, or on a real e-ink panel. The e-ink result is an emulated palette on a normal screen.
- Forced colours, reduced transparency and reduced motion were not exercised in a browser.
- T3's frame time, memory and battery cost were not measured. T3 is a sketch.
- Generating one field took about 0.3 to 4 ms on a Mac, and up to 14 ms under load. No phone was timed.
- The two-model test has not been run, so "two agents produce the same surface" is shown for the solver, not for choosing a role.
- Colour-blind readers were not simulated. Danger and success must carry a word as well as a colour.
- The numbers 0.04, 0.03 and 60 points come from the notion of a just noticeable difference and from looking at the prototype. They do not come from a study of readers.
- The owner has not seen it.
