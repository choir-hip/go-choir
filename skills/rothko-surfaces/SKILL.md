---
name: rothko-surfaces
description: Use when adding, changing or reviewing any visible surface in Choir (card, window, menu, sheet, input, button, list, toast, picture, theme) on the web, in Exact, in Autopaper or in Autoradio. Gives the role to pick, the content that shapes the field, the ink names, and the command that prints the exact result.
---

# Rothko surfaces

Every filled rectangle in Choir is a Rothko field: one tone, with an edge made from its content. You choose a **role** and a **content**, and sometimes an **identity**. Everything else is computed. Never pick a colour, radius, border or shadow.

Status: a design of 2026-12-24, not yet used by product code. Reasons and numbers: [the design system](../../docs/design/rothko-design-system-2026-12-24.md). How a field is drawn: [the governing field design](../../docs/design/rothko-field-visual-surface-2026-12-21.md), which wins where the two differ.

## 1. Choose the role

Take the first line that is true.

1. It fills the screen, as a page or a desk: `ground`. Add `--windows` when windows lie on it.
2. It is the one main action in view: `act`.
3. It covers other things and then goes away (menu, sheet, toast): `float`.
4. It can be moved, or stays in front while other things scroll (window, pane, player bar): `plane`.
5. It takes input or holds raw material (text input, search, code, empty slot): `well`.
6. Otherwise: `card`. If it speaks for someone else (a quoted source, a transcluded document, an app's tile), give it an identity: the host, the document, the app.

Not fields: a second action (it is a word in press ink), the three window buttons, progress tracks, underlines and selection marks, loading bars, marks in a chart. Menus, sheets and the bar are fields on every platform. A picture stays square, inside a card.

## 2. Choose the content

Take the first that exists: the object's `address@revision`; a picture's digest or its URL without the query; the accessible name of an input, menu, sheet or bar; the title of a container whose rows change; the visible words. A ground takes no content and no size. An address with no revision, such as `app:mail`, is never content: on a card it is the identity, and anywhere else you do not use it.

## 3. Rules

**R1. The edge is the content.** Never a test id, index, time, role or typed text.
- Wrong: `Ground(seed="story-card-3")`
- Right: `Ground(seed=story.address + "@" + story.revision)`

**R2. Separate by tone or space.** No outline, divider, pill, radius, shadow, bevel, blur or gradient.
- Wrong: a line between two rows; `box-shadow` on a menu
- Right: more space between the rows; the menu is a `float`

**R3. One field, one tone.** Other colours come from neighbours. No card on a card, unless the inner one has an identity.
- Wrong: a card that runs from red to orange
- Right: a story card with two source cards of their own tones

**R4. Name inks by job.** `read`, `quiet`, `press` for words that act, `danger` and `success` with a word that says so, `onAct` on an act. The face comes from [typography.md](../../mobile/docs/typography.md).
- Wrong: `color: accent` on a link
- Right: `press` ink in the Action face

**R5. One act in view.** Any other action is a word in press ink.
- Wrong: Play and Queue as two filled buttons
- Right: Play is the `act`; Queue is a word

**R6. A state never moves the edge.** Hover and press are washes, focus is a coat of the act's colour under the body, selected is weight and press ink, disabled is quiet ink with no projection.
- Wrong: `outline: 2px solid` on focus; `outline: none` with nothing in its place
- Right: `--state focus`

**R7. Leave room.** Use the printed `pad` and `gap` as least values, and do not clip a field's parent: the paint runs past the box.

**R8. It must work at T0 and T1.** The page chooses its tier once: T2 paints mottled brushwork across the solid interior (fields >= 40 pt, C14), T1 keeps the ragged/veil contour with a flat interior (low memory, `saveData`, or late frames), and T0 is flat print. Do not test for a device name or `gpuTier` (which reports `"low"` on all phones), and do not say anything by glow, motion or colour alone.
- Wrong: a warning that shows only as a red field
- Right: a warning in words, in `danger` ink

**R9. The veil is computed, never chosen.** A `float`, and a `plane` that content scrolls under (`--over`, such as the bar), is solid under its words and lets the page show through its margin. Keep every word inside the padding. Cards, wells, acts and desktop windows are never translucent.

If a theme fails, fix or refuse the theme; never patch one surface for it.

## 4. Do not copy the pattern next door

| Old code | Write instead |
| --- | --- |
| `border: 1px solid; border-radius: 12px; box-shadow` | the role, and nothing else |
| `border-radius: 999px` chip | a word in press ink; heavier when chosen |
| `border-bottom` between rows | row padding |
| a shadowed sheet or popover | `float` |
| `if (isRothkoFieldTheme(id))` | nothing: every theme is solved |
| `fill-opacity` on a coat | `opacity` on the path |

## 5. Ask the solver

From the repository root, with node 22.18 or later:

    node skills/rothko-surfaces/cli.mjs surface --theme rothko/dark --role card --content "Grid storage" --size 320x120
    node skills/rothko-surfaces/cli.mjs check
    node skills/rothko-surfaces/cli.mjs page /tmp/rothko.html lantern/light

The first prints seed 2160617421, body #560d13, projection #704d00, ink #f4ece2, padding 16 and edge e1414fec3eef4b92. If yours differs, stop and say so. Add `--on` with the parent's role when it is not the ground, `--windows` when the ground is a desk (for the desk itself, and for a dock tile on it), `--over` for a `plane` that content scrolls under (such as the bar), and `--identity`, `--state` or `--tier` as needed.

## 6. Before you finish

1. For each field, name its role, parent, content and identity.
2. Search your diff for hex colours, `border`, `radius`, `shadow` and seeds that are test ids. There should be none.
3. If you touched a theme or the solver, run `check` and `node --test skills/rothko-surfaces/solver.test.mjs`.
4. Look at it in one light and one dark theme, at T2 and T0, with keyboard focus on it.
5. Say which of these you did not do.
