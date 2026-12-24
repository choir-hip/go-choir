---
date: 2026-12-24
title: one Rothko design system, merged from two models' designs, with a solver and an agent skill
class: green
---
What: `docs/design/rothko-design-system-2026-12-24.md` (six roles, computed
colours, three tiers, ten proposals for the product code) and the skill
`skills/rothko-surfaces` with its solver, command line, prototype generator and
tests. No product code uses any of it.

Why: the owner, 2026-12-24: "the point of a design system is that it works
across models so actually we want both opus and agy to agree on it. they both
should build it then converge". This is the merge of the two designs.

Proof: `node --test skills/rothko-surfaces/solver.test.mjs`, 16 of 16. All 24
bundled theme sides and web presets solve: worst reading ink 7.18:1, worst other
ink 4.50:1, worst act or focus mark 3.06:1, least distance between two tones
0.040. Of 4,000 random themes 3,997 solve and three are refused with a reason.
Claude Opus and Gemini Neon both sign the text, on 2026-12-24. Neon made three
fixes, which Opus reproduced and accepted; Opus then made three small
corrections, which Neon checked and signed too. In a 10-brief
blind test across four models (Opus's key, Gemini Neon, Claude Sonnet 5.6,
DeepSeek v4.1 Flash) all four picked the same role in 10 of 10 briefs (with one
content divergence on a menu, fixed in `SKILL.md`). The prototype was viewed in
WebKit and Chromium across six themes and the 16-grey panel. Not proved: phones,
real e-ink, forced colours, re-running the blind test after the wording fix, and
the owner's verdict.

The owner's to settle (section 9 of the document): the look itself; light menus
darker than the page; the colours of neighbouring sources in ordinary themes;
whether a tone distance of 0.04 is enough outdoors on a phone; whether the
scumble earns its four coats of thirteen; whether the iPhone's glass menu stays.

Replaced: nothing. The two separate designs stay on their own branches and do
not land.

Undo: revert the commit; no code depends on it.
