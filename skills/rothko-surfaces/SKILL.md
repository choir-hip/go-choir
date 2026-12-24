---
name: rothko-surfaces
description: Use when adding, changing or reviewing any visible surface in Choir (card, window, menu, sheet, input, button, list, toast, theme) on the web, in Exact, in Autopaper or in Autoradio. Gives the role to pick, the content key that shapes the field, the solved colours, and the command that prints the expected result.
---

# Rothko surfaces

Every filled rectangle in Choir is a Rothko field: one tone, with an edge derived from its content. You choose two things, a **role** and a **content key**. Everything else is computed. Never pick a colour, radius, border or shadow.

Status: a proposal of 2026-12-24, not yet used by the product code. The reasons are in [the design document](../../docs/design/rothko-design-system-2026-12-24.md). The governing design of the field itself is [rothko-field-visual-surface](../../docs/design/rothko-field-visual-surface-2026-12-21.md); where the two disagree, that one wins until the owner decides.

## Choose the role

Take the first line that is true.

1. It fills the screen: `ground`. It has no edge.
2. Windows lie on it: `desk`. No words go directly on it.
3. It is the one main action in view: `act`.
4. It covers content and then goes away (menu, sheet, toast): `float`.
5. It can be moved or stacked (window, pane): `plane`.
6. It takes input or holds raw material (input, search, code, empty slot): `well`.
7. Otherwise: `card`.

A second action is not a field. Write it in `press` ink on its parent.

## Choose the content key

Take the first that exists.

1. The object's address and revision: `address@revision`.
2. For a picture: its asset digest, or its URL without the query.
3. For an input: its accessible name.
4. For a container whose rows change: its title or accessible name.
5. The visible words.

## Rules

**R1. The seed is content.** Never a test id, index, time, random number, role, theme, size or typed text.
- Wrong: `Ground(seed="story-card-3")`
- Right: `Ground(seed=story.address + "@" + story.revision)`

**R2. No outline, divider, pill, radius, shadow, bevel or lighting gradient.** Separate things by tone or by space.
- Wrong: a line between two rows, or `box-shadow` on a menu
- Right: more space between the rows; the menu is a `float`

**R3. One field, one tone.** Colour variety comes from neighbours and from projections.
- Wrong: a card with a red to orange gradient
- Right: a card whose source field beside it has another tone

**R4. Name inks by job.** `read` for reading, `quiet` for what is secondary, `press` for words that act, `danger` and `success` with a word that says so, `onAct` on an act. Never write a hex value or put the raw accent on words.
- Wrong: `color: accent` on a 15 point link
- Right: `press` ink

**R5. One act in view.** If two actions look equal, one of them is press ink.

**R6. Do not put a card on a card.** Use space, or a `well` when it receives something.

**R7. State does not change the edge.** Hover and press are washes, focus is the underpainting, disabled is quiet ink with no projection, selected is weight and press ink. Never remove focus.

**R8. The page chooses the tier, once.** Do not test for a device, and do not write a surface that needs a tier. If it fails at T0, its role or its words are wrong.
- Wrong: a warning that shows only as a glow
- Right: a warning in words, in `danger` ink

**R9. Leave room.** Gap between fields: at least 26 points for large fields, 10 for those with a short side of about 50 or less. Padding: at least 24 and 8. Do not clip a field's parent; the paint runs past the box.

**R10. Nothing moves at rest.** Motion follows a change and ends within 2.4 seconds. With reduced motion there is none.

**R11. Do not copy the pattern next door.** Older surfaces break these rules. Follow this page, and report what you found.

**R12. If a theme fails, fix or refuse the theme.** Never patch one surface for one theme.

**R13. An edge is not a proof.** Never ask anyone to trust something because its shape is familiar.

## Ask the solver

Run from the repository root.

    bun skills/rothko-surfaces/cli.mjs surface --theme rothko --scheme dark --role card --on ground --content "Grid storage" --size 320x120
    bun skills/rothko-surfaces/cli.mjs theme lantern light
    bun skills/rothko-surfaces/cli.mjs check

The first prints seed 2160617421, body #560d13, projection (`under`) #7d4f34, reading ink #f4ece2, and body digest e1414fec3eef4b92. If yours differs, the solver or the generator has changed: stop and say so. `--on` takes the parent's role. `--tier` takes 0 to 3; the body digest must not change with it.

`page` rebuilds [the prototype](../../docs/design/rothko-design-system-prototype-2026-12-24.html).

## Before you finish

1. For each field you added, name its role, parent and content key.
2. Search your diff for hex colours, `border`, `radius`, `shadow` and seeds that are test ids. There should be none.
3. If you touched a theme or the solver, run `check`. It must exit 0.
4. Look at the surface in one light and one dark theme, at T2 and at T0, with keyboard focus on it.
5. Say which of these you did not do.
