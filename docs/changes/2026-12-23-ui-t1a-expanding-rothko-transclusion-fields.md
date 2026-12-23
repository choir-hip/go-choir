---
date: 2026-12-23
title: ui-t1a expanding Rothko transclusion fields
class: orange
---
What: The reader's source cards and side notes (`CiteCard`, `SideNote`) are
replaced by three-state expanding Rothko transclusion fields (design
`texture-typography-columns-and-rothko-transclusion-2026-12-23.md`, T1a).
`rothko-field.ts` ports the zero-dependency SHA-256 and digest slicing so Svelte
and Exact pick the same red Rothko family (Vermilion, Venetian, Maroon, Umber,
Ochre, Cerulean) for a host or Texture document id, with `fieldPaint(identity,
content, theme)` moving the block split by up to 8%, toggling a 2–4% cool seam,
and falling back to `th.paper2`/`th.fieldElevated`/`th.accent2` (flat square
blocks without `field`). `source-field-types.contract` declares `FieldPaint`;
`source-field.contract` draws `RothkoField` and `FieldBand` with the section
4.5 layered radial-gradient and mask (no radius, outline or shadow) and
`SourcePreview` (State 1: an ~80%-width centered Rothko field directly below
its citing paragraph on panes `paneW >= 520`, and full column width on phones)
and `SourceExpanded` (State 2: full width under the citing paragraph, parsed
`before`/`hit`/`after` context or the live transcluded Texture one level deep,
`Open source`/`Open` and `Fold`). Citation marks are Unicode superscripts in
`th.accent` with a 24 px pressable area, underlined while open, and `Runs` no
longer sets `tabular-nums` on prose numbers.
`pages.contract` passes each window's frame width as `paneW` on the desk
(`vp.width` elsewhere); `members-reader.contract` adds `wideCite`, removes the
dead `sideNotes`/`toggleSideNotes` experiment, and asks for the open Texture
target in `rdocs` on every host. Reduce Motion disables the field fades and
layout transition.

Why: The small rectangles covered prose on Exact Web (tabular figures disable
wrapping there) and hung over the next paragraph; sources had no Rothko paint,
no quote context, no provenance in State 1 and no close. T1a fixes those
failures (F1, F2, F3, F4, F15) in shared Exact and TypeScript with no native
changes.

Proof: `bun exact.mjs contract build app.contract --json --errors-only`
returns `[]` (exit 0); `bun test rothko-field.test.ts reader-parse.test.ts
reader.test.ts rothko-typography.test.ts contract-design-rules.test.ts
desk-stage.test.ts` passes, including contrast gates over all six families with
their glow at full strength; `scripts/check-entries` and
`scripts/check-doc-standing` pass. Not proved: no browser, simulator or staging
screenshot yet.

Replaced: `CiteCard` and `SideNote` in `reader.contract`, the `sideNotes`
experiment state and action, and tabular figures on prose number runs.

Undo: revert the commit; `CiteCard`, `SideNote` and the tabular prose numbers
return.
