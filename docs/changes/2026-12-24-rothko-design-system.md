---
date: 2026-12-24
title: one Rothko design system, merged from two models' designs, with a solver and an agent skill
class: green
---
What: `docs/design/rothko-design-system-2026-12-24.md` (six roles, computed
colours, three tiers, the veil rule C13, ten proposals for the product code) and
the skill `skills/rothko-surfaces` with its solver, command line, prototype
generator and tests. No product code uses any of it.

Why: the owner, 2026-12-24: "the point of a design system is that it works
across models so actually we want both opus and agy to agree on it. they both
should build it then converge". Later on 2026-12-24 the owner retired the
platform glass exception: "I want the simplex menu to use Rothko fields on all
platforms. And we can have translucent Rothko fields as well (if resources
permit ofc)." This merges the two designs and adds the veil amendment (C13,
drafted by Gemini Neon, awaiting Claude Opus's signature).

Proof: `node --test skills/rothko-surfaces/solver.test.mjs`, 19 of 19. All 24
bundled theme sides and web presets solve: worst reading ink 7.18:1, worst other
ink 4.50:1, worst act or focus mark 3.06:1, least distance between two tones
0.040. For veils (C13): 14 of 24 bundled themes veil on `float` (10 light themes
fall back to opaque) and 22 of 24 veil on bar `plane --over` (the two Rothko
Daylight sides fall back to opaque); every veiling theme holds worst ink ≥ 4.52:1
over any theme tone or ink behind it (rest, pressed, focused) and middle
background contrast ≤ 1.12:1, with 11 coats at T2 and 5 at T1. Of 4,000 random
themes 3,997 solve and three are refused with a reason. Claude Opus and Gemini
Neon both signed the base text on 2026-12-24; the veil amendment (C13, N6
removed) was drafted by Gemini Neon and awaits Claude Opus's signature. In a
10-brief blind test across four models (Opus's key, Gemini Neon, Claude Sonnet
5.6, DeepSeek v4.1 Flash) all four picked the same role in 10 of 10 briefs (with
one content divergence on a menu, fixed in `SKILL.md`). The prototype was viewed
in WebKit and Chromium across six themes and the 16-grey panel, and the veil
scene (menu and bar over paragraphs of text) was viewed in Chromium across
`rothko/dark`, `rothko-daylight/light`, `signal/light` and `liquid-metal/dark`
at T2, T1 and T0. Not proved: phones, live scrolling on iPhone/iPad, photos or
video behind a veil, real e-ink, forced colours, re-running the blind test after
the wording and `--over` edits, Opus's signature on C13, and the owner's verdict.

The owner's to settle (section 9 of the document): the look itself (including
the veil); light menus darker than the page; the colours of neighbouring sources
in ordinary themes; whether a tone distance of 0.04 is enough outdoors on a
phone; whether the scumble earns its four coats of thirteen.

Replaced: nothing. The two separate designs stay on their own branches and do
not land.

Undo: revert the commit; no code depends on it.
