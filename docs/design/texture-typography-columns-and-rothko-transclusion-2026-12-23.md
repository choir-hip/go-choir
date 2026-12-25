# Texture typography, columns, and expanding Rothko transclusion (2026-12-23)

Standing: undecided | kind: wanted | settled-by: owner review and live Exact Web + iOS proof | note: design only; nothing here is built. Sections 1 and 2 describe `origin/main` at `13a477e7f` and Exact at pin `0aaf1c792`.

Class: green (design doc). Rollback: revert.

Owner, 2026-12-22:

> "have another agent, opus 5.6 low, work on typography for texture. and what happened to expanding transclusion? currently texture sources are small rectangles. they should be rothko fields"

> "also, we should never have those huge left/right margins. the default width of texture windows should be readable content width. make the content wider and it should split into columns. indeed, we have to do a deep dive on all the things we can do with text rendering. its key for both images and other content in exact textures, and expanding rothko fields for transclusion"

Builds on [Layout as Content](texture-as-layout-and-visual-surface-2026-12-21.md), [the Rothko field surface](rothko-field-visual-surface-2026-12-21.md), [the WIMP lens](choir-news-exact-wimp-lens-2026-12-21.md) and [the Texture block audit, section 4.5](textures-are-exact-and-yaegi-rlm-audit-2026-12-20.md).

Evidence marks: **[src]** read in source; **[compiled]** accepted or refused by the pin's own compiler (`contract build` on a probe file); **[inferred]** follows from source but was not seen running. Nothing in this document was run in a browser or on a phone.

Choir files are under `mobile/AutoradioLab/` unless a path is given. Exact paths start with `exact:`.

## 0. The short version

1. **Expanding transclusion was built as navigation, not as a field.** `3cf677235` added an unfold stack and a breadcrumb. A web source never got an unfolding form. The small rectangle is `SideNote`, an experiment from `29e01354f` (2026-11-11), which switches on by itself in any viewport 700 px or wider.
2. **It can also cover the text.** On the web, Exact turns wrapping off for a paragraph that contains tabular figures, and the reader marks every quantity as tabular. A note taller than its paragraph hangs over the next one on every host.
3. **Exact already has real multi-column layout** on the web, iOS and macOS. We have never used it. Our reference pages do not mention it.
4. **The margins are arithmetic.** A window takes 64% of the desk and the text inside is capped at 568 px. On a 1920 px desk that leaves 323 px empty on each side. There is also no way to resize a window: the functions exist, no control calls them.
5. **T1 needs no pin move and no native code.** The mechanisms it uses compile at the pin.

## 1. What happened to expanding transclusion

### 1.1 The history

| Commit | Date | What it did |
| --- | --- | --- |
| `29e01354f` | 2026-11-11 | First Exact reader. Added `CiteCard`, `SideNote` and `vp.width >= 700` together. |
| `c66e37f91` | 2026-12-21 | Design only. Section 2.2 asks for a story to unfold "as a nested visual field (a new `rothko_field`)" inside its parent. |
| `3cf677235` | 2026-12-21 | "Unfolding transclusion". Added `unfold.contract`, `members-unfold.contract` and `unfold-types.contract`. |
| `166953685` | 2026-12-22 | Transclusion metadata on Choir Desk documents. No change to the reader. |

In `reader.contract`, `3cf677235` changed four things: an inline Texture reference calls `openRef`; the card button "Open as page" became "Unfold"; related rows call `unfoldOpen`; `UnfoldBar` is drawn at the top. It did not touch `SideNote`, the body of `CiteCard`, or how a web source looks.

### 1.2 What "unfold" does today

`unfoldOpen` (`members-unfold.contract`) pushes an `UnfoldFrame` and calls `openPage(target, title)`.

- **On a phone,** `PageStage` (`pages.contract`) keeps a Paper root mounted underneath and shows the target page over it. Fold-back returns to the exact scroll position. This works, and stays.
- **On the desktop web,** `PageStage` takes its `deskOn` branch, which draws every open page as its own window and does not use the kept root. So "Unfold" opens another window. **[inferred from `members-deskstage.contract` `deskReconcileNow`]**

In neither case does anything expand inside the prose.

### 1.3 Why a source is a small dark rectangle

The words in the report ("2 politico.com", the quote, "Source") are the three children of `SideNote`:

1. `ReaderBody` derives `wide = vp.width >= 700` and `sideOn = sideNotes or wide`. `vp` is `exactViewport()`, the whole browser window, not the reader's own window. Every desktop reader has it on, even in a 320 px window.
2. `members-reader.contract` calls `sideNotes` an experiment that no control reaches. The `or wide` turns it on regardless.
3. Pressing a citation adds a key to `openCites`. `BlockView` then sets `noted`, and the first open citation becomes a `SideNote` in place of a `CiteCard`.
4. `SideNote` is `width="9.375rem"` (150 px), `border-radius=th.radiusCard` (12 px in `themes/rothko.json`), `background-color=th.paper2` and `box-shadow=th.shadow1`: a small, rounded, shadowed card. It has no field paint.

### 1.4 Two defects behind the look

**The text may not wrap at all on the web.** `exact:host/web/textflow-glue.js` skips a paragraph when any run has a `font-variant-numeric` other than `normal`, because a canvas cannot measure it; the browser lays the paragraph out as if the obstacle were absent. Exact documents this (`exact:docs/contract-for-agents.md`, "Text wrapping around shapes on web"). Our `Runs` component sets `tabular-nums` on every `num` run, and `reader-parse.ts:509` makes a `num` run from every quantity span. In such a paragraph the note sits on top of the words. **[src; the overlap itself is inferred]**

**The note can hang over the next paragraph.** The note is absolutely placed in a box that holds one paragraph, so the box is only as tall as that paragraph. The next paragraph is outside the box and does not wrap.

### 1.5 Present, missing, regressed

| Part | State |
| --- | --- |
| Unfold stack, breadcrumb, fold-back, kept Paper root | Present (phone) |
| Unfold in place on the desk stage | Missing; opens a window |
| A web source that expands inside the prose | Never built |
| Rothko paint on a source | Never built; `rothko_field` exists only in `frontend/src/lib/surface/` (Svelte) |
| The quote in its context | Parsed (`ReaderCite.before`, `.hit`, `.after`), never drawn by any contract |
| Provenance (check badge) | In `CiteCard`; lost in `SideNote` |
| Closing the open source | In `CiteCard`; `SideNote` has no close, so the reader must press the numeral again |
| A typed `transclusion` block | Designed (audit, section 4.5) as `BlockTransclusion`; that type is in no code. The older format's `transclusions` list only carries quotes |

Nothing regressed in `3cf677235`. The desk stage exposed an older experiment to every desktop reader.

## 2. What Exact can really do at `0aaf1c792`

"Yes" for iOS means the source or Exact's own documentation says iOS draws it. It does not mean we have seen it.

### 2.1 Columns

| Capability | Web | iOS | Notes |
| --- | --- | --- | --- |
| `column-count`, `column-width`, `columns` | Yes | Yes | The browser's own on the web; on Apple the kernel cuts and `exact:host/apple/Sources/ExactKit/Columns.swift` paints. Only on `view` or `text`; refused on `row` and `column` **[compiled]** |
| `column-gap`, solid `column-rule` | Yes | Yes | |
| `column-fill` `balance` or `auto` | Yes | Yes | `balance` is the default |
| `break-inside="avoid"`, `break-before/after`, `widows`, `orphans` | Yes | Yes | Widows and orphans default to 2 |
| `column-span: all` | **No** | **No** | Refused by name; "end the column flow and put the spanning content after it" **[compiled]** |
| Column count bound to state | Yes | Yes | **[compiled]** |

Four rules from `exact:kernel/src/fragment.rs` decide how the reader must be written:

- On native hosts a box with its own background, border, radius, shadow or height is kept whole in one column. So is a row, a wrapping flex box or a grid.
- One-node Markdown is kept whole. The reader's `mdMode` therefore cannot flow in columns.
- A paragraph flows if the boxes above it are plain blocks or non-wrapping `column` boxes.
- Chrome would split some of those boxes. Write `break-inside="avoid"` on each, so both hosts agree.

### 2.2 Text around shapes

| Capability | Web | iOS | Notes |
| --- | --- | --- | --- |
| `wrap-flow="both"` with `shape-outside` | Yes | Yes | `circle()`, `ellipse()`, `inset()`, `polygon()` to 64 points **[compiled]** |
| `shape-margin` | Yes | Yes | Lengths only |
| Auto-height paragraphs around a shape | Yes | Yes | Exact's Article scene; conditions below |
| Shape from an image outline | **No** | **No** | Refused **[compiled]** |
| CSS `float` | **No** | **No** | Refused **[compiled]** |
| Justified text beside a shape | **No** | Not verified | The web sets those lines from the start edge; Exact lists justification in fragments as owed |
| Tabular figures or font features in a wrapped paragraph | **No** | Not verified | The web drops the wrapping (section 1.4) |

Auto-height wrapping needs all of these (`exact:kernel/src/flow.rs`):

- the obstacle's parent is a positioned block, not a `column` or `row`;
- the obstacle's `top` is a length;
- every box between that parent and the text is a plain block.

`BlockView`'s root is a `column`, so a wrapper around several `BlockView`s is refused today. Its root must become `view`.

**Wrapping and columns do not compose yet.** When the kernel cuts a paragraph into columns it asks for the line positions with no obstacles (`exact:kernel/src/fragment/cut.rs:461`, `exclusions: &[]`). The web glue places wrapped lines itself, with no code for columns. No Exact test covers the pair in one paragraph as far as this search found. **Rule: text wraps around a field only when the layout has one column.**

### 2.3 Editorial typography

| Capability | Web | iOS | What to do |
| --- | --- | --- | --- |
| `text-align="justify"`, `text-indent` | Yes | Yes | Body stays ragged right (section 3.4) |
| `hyphens="auto"` | Yes | Yes | Android and Linux not relied on. Wrapped lines break at soft hyphens only |
| `text-wrap="balance"` | Yes | Yes | Up to six lines; headlines and deks |
| `text-wrap="pretty"` | **No** | **No** | Refused **[compiled]**; widows and orphans cover columns |
| Drop cap | Build it | Build it | No `initial-letter` or `::first-letter` **[compiled]**. A box with `wrap-flow`, as in Exact's Article scene |
| Small caps | By feature | By feature | `font-variant-caps` is refused; `font-feature-settings="'smcp'"` compiles. A face without the feature shows nothing |
| Oldstyle figures | By feature | By feature | `'onum'`; the named keyword is refused **[compiled]** |
| Tabular figures | Yes | Yes | Tables and readouts, never prose |
| Hanging punctuation | **No** | **No** | A quote mark can be placed by hand in the margin |
| Superscript | **No** `vertical-align` on text | Same | Use the Unicode figures ¹²³ |
| Optical size, variable axes, `text-box` trim | Yes | Yes | Optical size is automatic when the face has the axis |

### 2.4 Pictures and figures

| Capability | Web | iOS | Notes |
| --- | --- | --- | --- |
| Figure and caption kept together in a column | Yes | Yes | `break-inside="avoid"` |
| Full-width figure between column groups | Yes | Yes | End one column group, draw it, start the next |
| Figure with text beside it | Yes | Yes | One column only |
| Soft picture edges | One gradient | One gradient | `mask-image` takes one; nest two boxes for four edges **[compiled]** |
| Picture sequence | Build it | Build it | A run of full-width figures; no new Exact feature |

### 2.5 Painting a Rothko field

| Capability | Web | iOS | Notes |
| --- | --- | --- | --- |
| Up to four gradients on a box | Yes | Yes | A fifth is refused **[compiled]** |
| `mask-image` | Yes | Yes | One gradient |
| `filter="blur()"` on a box | Yes | Yes | iOS draws the box as a picture first, so masks are the first choice |
| `mix-blend-mode` on a box | **No** | **No** | SVG elements only **[compiled]** |
| Canvas 2D (`canvas surface=`) | Yes | Yes | `draw()` in `app.ts`; Core Graphics on iOS. No surface in our app yet |
| GPU surface | Yes | Yes | Needs a Rust crate. On Android a GPU canvas with children drew nothing |

### 2.6 Motion

- Exact lays text out once, at the end state. `width` does not animate; numeric `height` does.
- `-exact-layout-transition` slides a box from its old place to its new one. Line breaks change in the first frame.
- `keyframes` and `-exact-exit-animation` fade things in and out.

So a field cannot push the words aside one line at a time. It can appear in its final shape while everything below slides down. That is the effect specified here.

## 3. No dead margins: windows and columns

### 3.1 The arithmetic today

`deskDefW` is 64% of the desk. `deskMeasureWidth` caps the body at 680 px. `ReaderBody` caps it again at `38rem` and pads 20 px a side, so the text is never wider than 568 px.

| Desk width | Window | Text | Empty on each side |
| --- | --- | --- | --- |
| 1440, default | 906 | 568 | 169 |
| 1920, default | 1213 | 568 | 323 |
| 1920, tiled alone | 1896 | 568 | 664 |

### 3.2 The default window

| | Value |
| --- | --- |
| Outer width | **688 px**, or the desk if narrower |
| Side margins | **32 px** |
| Text width | **624 px** |
| Body size | **20 px** (1.25rem) |
| Height | 86% of the desk (today 68%) |

The brief asked for 620 to 660 px of text and also 66 to 72 characters. At today's 18 px those disagree: Iowan Old Style averages 0.44 em per character, so 624 px holds about 79. At 20 px it holds about 71. Raising the size satisfies both. (Measured on one English sentence with the installed faces.)

This applies to `reader` and `doc` windows. Other kinds keep their present default.

### 3.3 Columns by window width

The input is the reader's own width, `paneW`, never the viewport.

| `paneW` | Columns | Side margin | Gap | Column width | Body size |
| --- | --- | --- | --- | --- | --- |
| under 600 | 1 | 20 | none | fills | 18 px |
| 600 to 759 | 1 | 32 | none | fills | 20 px |
| 760 to 959 | 1 | 64 | none | 632 to 831 | 22 px |
| 960 to 1420 | 2 | 40 | 40 | 420 to 650 | 18 px under 520, else 20 px |
| 1421 to 1960 | 3 | 40 | 40 | 420 to 600 | same |
| over 1960 | 4 | 40 | 40 | 440 and up | same |

- The theme's `scale` multiplies the body size.
- **Large text wins over columns.** The count is the smaller of the table's and the number of 22 em columns that fit. At accessibility sizes the page returns to one column.
- An iPhone always has one column. A landscape iPad has two from the same rule.
- **Open point, default taken.** At 959 px one column holds about 86 characters, longer than ideal. Starting two columns at 880 px brings the worst line to about 77. The table keeps 960 as briefed.
- The brief offered three columns or two with a side rail above 1420. This takes three: a rail would be an empty margin whenever nothing is open.

### 3.4 Bands: columns nobody has to scroll back up

One balanced flow over a long story would make each column several screens tall. The reader would scroll to the bottom, then back to the top for the next column. So the story is cut into **bands**.

- A band is a run of blocks laid out in columns, at most about 85% of the window tall.
- Between bands sit full-width things: the masthead, wide figures, tables, scenarios, and an expanded field.
- This also supplies what `column-span` would have.

`bandsOf(blocks, cols, colPx, sizePx, paneH, openWide)` is a new pure function in `reader-bands.ts`. It returns a list of `{ id, kind: "flow" | "span", from, to }`.

- Height is estimated from characters: `ceil(chars * 0.44 * size / colPx) * lineHeight`. An error makes a band a little taller or shorter; the browser and the kernel still do the real balancing.
- A heading is never the last block of a band.
- With one column the whole story is one band, split only by full-width items.

The shape compiles at the pin **[compiled]**:

```contract
for band in bands key=band.id
  if band.kind == "flow"
    view column-count=cols column-gap=40 widows=2 orphans=2 width="100%"
      for b in doc.blocks.slice(band.from, band.to) key=b.id
        BlockView(...)
  else
    view width="100%"
      SpanView(...)
```

`ReaderArticle`'s root and every column group must be `view`. List items (a `row`), quotes, code and tables take `break-inside="avoid"`. A sub-heading takes `break-after="avoid"`.

### 3.5 Resizing

`resizeWindow` and `moveWindow` exist in `desk-stage.ts` with tests, and no contract calls them. T1 adds:

- a grip on the right edge and the bottom right corner, using `pan=` and `cursor=` (**[compiled]**; Exact's Reflow demo resizes columns this way);
- dragging the title bar to move the window;
- a keyboard path: the grip takes focus and the arrow keys resize it (not yet checked at the pin);
- a transition only on release. During a drag, layout follows the pointer directly.

`saveDeskFrames` and `loadDeskFrames` are not wired either. Until they are, a resized window returns to its default on reload.

### 3.6 Type

| Role | Specification |
| --- | --- |
| Headline | `fontHead`, 600, balanced. 30 px on a phone, 40 in one column, 52 across two or more; line height 1.08 |
| Dek | `fontText` italic, 1.2 times body, balanced, `th.muted`; at most 60 characters wide |
| Byline and meta | `fontLabel`, footnote size, one line |
| Body | `fontText`, line height 1.55 in one column, 1.45 in columns |
| Paragraphs | Space of 0.7 em in one column. In columns: no space and a 1.2 em indent, except after a heading, figure or field |
| Sub-heading | `fontHead`, 1.15 times body; one line of space above, a third below |
| Drop cap | Three lines, `fontHead`, `th.accent`, first paragraph, **one column only** in T1 |
| Citation mark | Unicode superscript figure in `th.accent`, with a pressable area of at least 24 px |
| Figures in prose | Proportional. `tabular-nums` leaves `Runs` and stays in tables, claims, scenarios and clocks |
| Alignment | Ragged right |

Ragged right is chosen because columns of 50 to 60 characters open wide gaps when justified, and because wrapped lines are not justified on the web.

The drop cap is drawn only when the first run is plain text starting with a letter. The cap is hidden from screen readers and the paragraph keeps its full text as its label. Speech is unaffected: it reads `doc.plain`.

## 4. Expanding Rothko fields

### 4.1 What the three references share

- **Red, Brown and Black (1958):** a luminous crimson ground. Two or three stacked blocks nearly fill the width. Edges are soft. A thin cool seam sits between warm masses.
- **Seagram Mural:** a dark monolith framed by matte maroon. Depth comes from closeness of tone, not brightness.
- **Kunsthalle Basel poster:** one saturated vermilion block on brown, with plain black type on it.

The rules that follow:

1. No corner radius, outline or drop shadow.
2. Two or three stacked blocks in unequal heights, never halves.
3. Soft edges on all four sides, so the ground shows through.
4. At most one cool seam, 2 to 4% of the height.
5. Text sits on the calmest, darkest block. Bright blocks carry a word or two, or nothing.

### 4.2 Three states

**State 0: the mark.** A superscript figure in the prose. Pressing it opens State 1. A mark whose field is open is underlined in `th.accent`.

**State 1: the preview field.**

- One column, `paneW` of 600 or more: a field 15rem wide and 10.5rem tall at the right, with the prose wrapping around it (`wrap-flow="both"`, `shape-outside="inset(0)"`, `shape-margin=20`).
- A phone, or two or more columns: a field the width of the column, directly under its paragraph, kept whole.
- It shows the number, the host, and up to four lines of the quote. The whole field is one button: "Expand source 2, politico.com".
- **It never covers text.** The fixed height lets the wrapper take a minimum height of 11.5rem, and the wrapper holds the citing paragraph and up to two plain paragraphs after it. If the next block is not a paragraph, the wrapper simply ends lower.

**State 2: the expanded field.**

- One column: the full text width, directly under the citing paragraph. Everything below slides down.
- Two or more columns: the full window width, **after the band that holds the citation**. The columns above keep their places, because closing the band early would rebalance text the reader has already read. The page scrolls just enough to show it.
- One field is expanded at a time in a document. Expanding a second folds the first back to State 0.

Contents of State 2, top to bottom:

| Block | Holds |
| --- | --- |
| Upper block | Number, host, and the check result in words ("Quote found", "Not checked") |
| Seam | Nothing |
| Main block | Title; then `before`, **`hit`** and `after`: the quote inside the passage it came from. The quote is at full strength, its context in `th.muted` |
| Foot | "Open source" or "Open", and "Fold" |

For a **Texture**, the main block holds the live document: its title, dek and opening blocks in the reader's own type.

- One level deep. A citation inside it opens as a page, because a component that contained itself would have no bound.
- It pins the revision the citation names, and shows "Newer version" when there is one.
- "Open" calls the existing `unfoldOpen`, so the stack and breadcrumb keep their use for full reading.

**Folding.** "Fold", the numeral or Escape returns to State 0. Focus returns to the numeral.

### 4.3 Motion

| Moment | Motion |
| --- | --- |
| 0 to 1 | The field fades in over 240 ms. Text takes its new lines at once |
| 1 to 2, one column | The field fades in at full size; blocks below slide with `-exact-layout-transition` over 320 ms |
| 1 to 2, columns | The field fades in; later bands slide. Blocks inside columns carry no transition, or they would fly between columns |
| 2 to 0 | Fade out over 160 ms, then slide |
| Reduce Motion | No movement; every change is immediate |

Only bands after the open field carry the transition, not every paragraph.

### 4.4 Colour: a source always keeps its family

`fieldPaint(identity, content, theme)` in a new `rothko-field.ts` returns the paint. It ports SHA-256 and digest slicing from `frontend/src/lib/surface/digest.js`, which has no dependencies, so the Svelte and Exact surfaces agree.

- **Identity** is the source's host, or the document id for a Texture. It picks the family and the order of the blocks. Politico always has the same colours in the same order.
- **Content** is the quote. It moves the split between blocks by up to 8% and turns the seam on or off.

Families for the red theme. Each ratio is ivory `#F4ECE2` on the flat text block.

| Family | Upper block | Text block | Seam | Ivory ratio |
| --- | --- | --- | --- | --- |
| Vermilion | `#A8321F` | `#241A1B` | `#27475A` | 14.5 |
| Venetian | `#7A1518` | `#5A0F13` | `#1C3240` | 11.9 |
| Maroon | `#5A0F13` | `#241A1B` | `#7A1518` | 14.5 |
| Umber | `#7A1518` | `#33201A` | `#27475A` | 13.2 |
| Ochre | `#6B4414` | `#4A2E12` | `#5A1613` | 10.6 |
| Cerulean | `#27475A` | `#1C3240` | `#7A1518` | 11.4 |

Gates, as tests over every family with its glow applied at full strength:

- body and quote text at least 7;
- muted text at least 4.5;
- the upper block at least 4.5 for its label, which is always ivory. Vermilion is the tightest: 5.7 flat, 4.9 under a 0.22 glow. Muted text there measures 3.7 and is not allowed.

Neighbouring sources may share a family. The numeral identifies a source; colour never does so alone.

Other themes take their blocks from `th.paper2`, `th.fieldElevated` and `th.accent2`, with the same geometry. A theme without `field` gets flat square blocks.

### 4.5 The paint

It works today with gradients and masks. The mask is on a layer behind the text, so the words are never faded. This compiles at the pin **[compiled]**:

```contract
component RothkoField
  props
    paint: FieldPaint
    testId: string
  slot
  view
    view testId=testId position="relative" width="100%" box-sizing="border-box" break-inside="avoid" padding="26px 30px"
      box position="absolute" inset=0 pointer-events="none" aria-hidden=true mask-image="linear-gradient(90deg, transparent 0%, #000 5%, #000 95%, transparent 100%)"
        FieldBand(from=0, size=paint.topPct, ink=paint.top, glow=paint.glow, shade=paint.shade)
        FieldBand(from=paint.topPct, size=paint.seamPct, ink=paint.seam, glow="transparent", shade="transparent")
        FieldBand(from=(paint.topPct + paint.seamPct), size=(100 - paint.topPct - paint.seamPct), ink=paint.body, glow=paint.glow, shade=paint.shade)
      column width="100%" position="relative" gap=8
        children

component FieldBand
  props
    from: number
    size: number
    ink: string
    glow: string
    shade: string
  view
    box position="absolute" left=0 right=0 top=`${from}%` height=`${size}%` background-color=ink
      mask-image="linear-gradient(180deg, transparent 0%, #000 9%, #000 91%, transparent 100%)"
      background-image=`radial-gradient(110% 80% at 36% 28%, ${glow} 0%, transparent 72%), radial-gradient(90% 90% at 82% 84%, ${shade} 0%, transparent 70%)`
```

- The outer `break-inside="avoid"` is required. The colour is on inner layers, so the kernel does not see a decorated box and would otherwise cut the field in two.
- The padding keeps text inside the fully opaque part of the mask. A test checks this at the narrowest field.
- At most two gradients per block, so the limit of four is never near.

### 4.6 The red theme

Today `themes/rothko.json` is one red from edge to edge: the desk and the page are both `#3A070B`. The references have a luminous outer field with dark masses floating in it.

| Token | Today | Proposed | Used for |
| --- | --- | --- | --- |
| `stage` (new) | none | `#5E1115` Venetian crimson | The desk; the ground behind a phone page |
| `monolith` (new) | none | `#1F1819` charcoal umber | The reading surface of story and document windows |
| `monolithWarm` (new) | none | `#2D2220` warm umber | Quotes, tables and code on the monolith |
| `paper`, `paper2` | `#3A070B`, `#560D13` | unchanged | Every other page |
| `fg`, `muted` | ivory, sand | unchanged | |
| `accent` | `#27B2AA` teal | `#F2714B` vermilion | Marks, links, actions |
| `accent2` | `#E8C67D` gold | `#9DBBC8` cerulean | Texture references, the seam |
| `onAccent` | `#072221` | `#1F0A07` | |
| `danger` | `#FF8577` | `#FFB4A6` | Must not be mistaken for vermilion |

Contrast, computed:

| Ink | Stage | Monolith | Warm monolith |
| --- | --- | --- | --- |
| Ivory | 11.5 | 14.9 | 13.2 |
| Sand | 7.5 | 9.8 | 8.7 |
| Vermilion | 4.6 | 6.0 | 5.3 |
| Cerulean | 6.6 | 8.6 | 7.6 |

- **On a phone** the monolith has an 8 px margin of crimson at the sides and the top, with soft edges. Red still frames the page.
- **On the desk** story and document windows lose their corner radius, and their title bar takes the monolith colour. The shadow stays: windows overlap and need depth. Fields inside have none.
- The diagonal hatch in `fieldGround` is dropped for this theme. It reads as fabric, not paint.
- `success` stays teal as the one status colour.
- Rothko Daylight keeps its colours and gets the same geometry. Its three new tokens take today's `paper` and `paper2` values.

**This replaces the teal and gold accents, a visible change of identity** on every page of the theme. It lands separately so the owner can judge it alone.

## 5. Build plan

Every slice is shared Exact and TypeScript. No Swift, Kotlin or pin move in T1 or T2. All are orange with one review seat, and each lands alone with its own change entry.

### T1. Works at the pin today

Order: T1a, T1b, T1c, T1d. T1a fixes the visible defect and depends on nothing.

**T1a. Fields replace the rectangles**

| File | Change |
| --- | --- |
| `rothko-field.ts` (new), `rothko-field.test.ts` (new) | Digest port, families, `fieldPaint` |
| `source-field-types.contract` (new) | `FieldPaint` |
| `source-field.contract` (new) | `RothkoField`, `FieldBand`, `SourcePreview` (State 1), `SourceExpanded` (State 2) |
| `reader.contract` | Delete `SideNote` and `CiteCard` (`mdMode` uses `SourceExpanded` instead). `BlockView`'s root becomes `view`. Remove `tabular-nums` from the `num` run. `sideOn` becomes `paneW >= 600 and cols == 1`. Group a noted paragraph with up to two plain paragraphs after it |
| `reader-parse.ts` | Superscript citation text |
| `members-reader.contract` | Add `wideCite`. Remove `sideNotes` and `toggleSideNotes`. Add the open Texture target to the `rdocs` request, on every host |
| `pages.contract` | Pass `paneW`: the frame's width on the desk, `vp.width` elsewhere |
| `app.ts`, `app.contract` | Register the paint answer and the new state |

`rdocs` is empty on phones today by design (one fetch per page). T1a adds at most one document, and only while a Texture field is expanded.

**T1b. Windows the width of their content**

| File | Change |
| --- | --- |
| `desk-layout.ts`, `members-deskstage.contract` | `defaultFrame` takes the page kind. The two copies change together |
| `desk-stage.contract` | Delete `deskMeasureWidth` and `deskBodyMeasure`. Add the grips and title drag |
| `desk-stage.ts` | Delete `readingMeasureWidth`. `resizeWindow` and `moveWindow` get their first callers |
| `reader.contract` | Remove both `max-width="38rem"` caps; use section 3.3's margins |
| `desk-stage.test.ts`, `desk-layout.test.ts` | The 680 px assertions (S8) and default geometry (L2) change |

**T1c. Columns and type**

| File | Change |
| --- | --- |
| `reader-bands.ts` (new), `reader-bands.test.ts` (new) | `bandsOf`, `columnsFor(paneW, size)` |
| `reader.contract` | `ReaderArticle` root to `view`, bands, the type table, the drop cap |
| `texture-block-views.contract` | `break-inside="avoid"` on each typed block; tables, scenarios and timelines are full width |
| `mobile/docs/typography.md` | The new roles and figure rule |

**T1d. The red theme**

| File | Change |
| --- | --- |
| `themes/rothko.json`, `themes/rothko-daylight.json`, `themes-bundled.ts`, `themes.ts` | Tokens of section 4.6, with fallbacks for themes that lack them |
| `mobile/exact-package/interface/spine.json`, `mobile/exact-package/exact.json` | Three new strings in the `Theme` shape |
| `desk-stage.contract`, `reader.contract` | Use `stage`, `monolith`, `monolithWarm` |
| `rothko-typography.test.ts`, `themes.test.ts` | RT1's colour assertions change |

**Failure list, written before the code**

| Id | Failure |
| --- | --- |
| F1 | A preview covers any word of the citing paragraph or the next one, with a number in both |
| F2 | A field has a corner radius, outline or shadow |
| F3 | The same host gets different families on two stories, or on web and iPhone |
| F4 | A text and block pair falls below the gates of 4.4 |
| F5 | A field is cut across two columns |
| F6 | A default story window on a 1440 or 1920 desk has more than 40 px between its edge and its text |
| F7 | The column count follows the viewport and not the window |
| F8 | A band with two columns is taller than the window, for a story of ordinary paragraphs |
| F9 | Expanding a field moves text above it when there are two or more columns |
| F10 | A heading is the last line of a column or band |
| F11 | Fold loses the reading position or keyboard focus |
| F12 | With large accessibility text, columns are narrower than 22 em |
| F13 | An iPhone in portrait shows columns, or a side-by-side preview |
| F14 | A drop cap changes what is spoken or read by a screen reader |
| F15 | Reduce Motion still shows movement |

**Proof.** On Exact Web at staging: one story with a number in the cited paragraph, at window widths 400, 688, 959, 960, 1421 and 1961, in each of the three states, with screenshots; F1, F5, F6 and F9 checked by reading box positions, not by eye. On an iPhone: the same story, all three states, Reduce Motion on and off. Then the owner's verdict on the look. Run `scripts/check-live-paper-health` after each deploy, as always.

### T2. Figures and wrapping inside columns

1. **Settle whether wrapping and columns compose.** One probe app: a wrapped, `break-inside="avoid"` paragraph inside two columns, on the web and the simulator. The kernel asks for line positions only when a paragraph would cross a column's end **[inferred]**, so a paragraph kept whole may work.
   - If it works: drop caps and side previews in columns.
   - If not: report it upstream with the probe. The T1 rule stands. No local patch.
2. **Figure roles.** `FigureView` gains a role derived from the picture's shape and place, not chosen by a model: `column`, `wide` (full width), `beside` (one column) and `sequence` (consecutive wide figures with 8 px between them and one caption block). Pictures keep their own proportions; today they are cropped to 200 px tall.
3. **The typed transclusion block.** Landed as `BlockTransclusion` in vocabulary lock `3.0.0` (`bebdbc0a6`; `internal/texturedoc/lock/3.0.0.json` is now immutable). It starts in State 1 or 2 without a press.
4. **Unfold in place on the desk.** `unfoldOpen` replaces the page inside its own window and keeps the stack, instead of opening another. Opening a separate window becomes the explicit act.
5. **Restore window sizes** by wiring `saveDeskFrames` and `loadDeskFrames`.

Editing `internal/texturedoc` waits for the K24 mission's owner of that package, to avoid two format changes at once.

### T3. Real paint, and Textures that compose their own layout

1. **A painted field.** A Canvas 2D surface, `canvas surface=rothko(...)`, drawn from `app.ts` with the geometry of `geometry.js`: uneven edges, layered coats, grain from a small bundled tile.
   - It is a sibling behind the text, never a parent of it.
   - It draws when content, size or theme changes, and never while idle.
   - The gradient field stays as the first frame and the fallback.
   - Gate: no dropped frames while scrolling a story with six fields on the owner's iPhone, and no draws while idle. If it fails, the gradients stay.
   - A GPU crate only if Canvas 2D fails that gate and the look is wanted.
2. **Masked pictures.** The same edge on story images.
3. **Layout as content, under [K24](../definitions/choir-exact-textures-cutover-and-markdown-deprecation-2026-12-22.md).** Desks write intent, never style: a figure's role, a pull quote, a full-width break, a transclusion and its opening state. The block shapes already refuse colour, size and font fields, and that holds. Columns, sizes and palettes stay with the reader. Visualizations (`chart`, `graph`, `scene`) belong to **`choir.texture_doc.v4`** (lock `4.0.0`, [texture-doc-v4-visualizations-2026-12-25.md](texture-doc-v4-visualizations-2026-12-25.md)), not `3.0.0` (`BlockTransclusion`), and always render as full-width span bands (`band.kind == "span"`) between column flows.

## 6. Not verified, and what could go wrong

- **Nothing here has been seen running.** The compiler accepting a shape does not prove how it looks. T1a starts with a screenshot of `RothkoField` on both hosts.
- **iOS columns are new to us.** The kernel and painter exist and Exact's fixtures cover breaks, but we have not run them. Text selection and citation presses inside a column that continues in the next one need a check on a phone.
- **Changing `BlockView` from `column` to `view`** lets neighbouring vertical margins collapse. Spacing above headings will shift and must be set again by the type table.
- **Safari and Firefox wrapping** is listed by Exact as not driven beyond its line-break tests.
- **Cost.** Six masked layers per screen should be cheap, but this is unmeasured on a phone.
- **Estimated band heights** may leave one band short. That looks uneven; it loses no text.
- `docs/reference/exact/capabilities.md` does not describe multi-column layout, and the older pages describe earlier pins. T1c corrects that page in the same change.

## 7. Decisions for the owner

Each has a default, so nothing waits.

| Question | Default taken |
| --- | --- |
| Replace the teal and gold accents with vermilion and cerulean? | Yes, in its own landing (T1d) |
| Two columns from 960 px, or from 880 for shorter lines? | 960 |
| One expanded field at a time? | Yes |
| Body text ragged or justified? | Ragged |
