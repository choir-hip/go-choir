---
date: 2026-12-24
title: a proposed design system around the Rothko field, with a reference solver and an agent skill (designer "opus")
class: green
---
What: one of two independent proposals for a design system built on the
Rothko field: `docs/design/rothko-design-system-2026-12-24.md` (research,
primitives, computed relationships, four rendering tiers, twelve numbered
proposals for the product code), the skill `skills/rothko-surfaces` with a
solver and a command line, and a prototype page that opens from disk. No
product code uses any of it.

Why: the owner asked on 2026-12-24 for general primitives and computed
relationships that hold for every theme and every GPU level, with every
rectangle derived from its content.

Proof: `bun skills/rothko-surfaces/cli.mjs check 4000` exits 0 over 14 bundled
theme sides and 10 web presets; worst reading ink 7.18:1, worst other ink
4.50:1, worst act or focus mark 3.06:1. The prototype was viewed in Chromium
and WebKit. Not proved: phones, Exact's native drawing, real e-ink, forced
colours, reduced motion, GPU cost, and the owner's verdict.

Replaced: nothing. The governing field design is unchanged.

Undo: revert the commit; no code depends on it.
