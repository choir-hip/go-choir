---
date: 2026-12-24
title: Rothko-inspired design system specification, agent skill and interactive prototype (neon)
class: green
---
What: Added the independent "neon" Rothko design-system specification (`docs/design/rothko-design-system-2026-12-24.md`), the agent-facing operational skill (`skills/rothko-surfaces/SKILL.md`), and a self-contained prototype specimen lab (`docs/design/rothko-design-system-prototype-2026-12-24.html`) reusing `frontend/src/lib/surface/{digest,color,geometry}.js`. Defines numbered primitives (`P1`–`P7`), deterministic computed OKLCH/OKLab and Dual Contrast (WCAG 2.x + APCA W3 0.0.98G-4g) relationships (`C1`–`C10`), four progressive complexity tiers (`T0`–`T3`) with cross-tier invariants, twelve unambiguous agent rules (`R1`–`R12`), worked golden examples, and six numbered proposals (`Prop1`–`Prop6`) for orchestrator-owned surface files.

Why: Choir needs a general, theme-independent and GPU-tier-independent design system grounded in content-addressed Rothko fields (no plain/rounded rects, no borders, no directional shadows) that both humans and independent coding models execute identically across `choir.news`, Exact Web, Autopaper, and Autoradio.

Proof: Ran the token and Dual Contrast solver across all 27 theme-scheme configurations (14 bundled mobile theme schemes + 10 web `theme.ts` presets + 3 adversarial synthetic user themes, plus 162 transclusion fields): 27/27 passed with worst-case `fg` `7.45:1` / `75.0 Lc`, `muted` `4.76:1` / `60.2 Lc`, `onAccent` `4.92:1` / `47.1 Lc`, interaction states `7.25:1` / `76.2 Lc`, transclusion coats `7.85:1` / `83.3 Lc` (`±15%` shift `6.63:1` / `65.2 Lc`), and `|ΔL(R2, R0)| >= 0.039`. Rendered and visually inspected 6 headless Chromium screenshots of the prototype across Rothko Triad, Rothko Daylight, all tiers (`T0`–`T3`), and a 12-theme matrix; `scripts/check-entries` and `scripts/check-doc-standing` pass. Not proved: Safari/WebKit, Firefox, iOS/Android native builds/simulators, physical e-ink hardware, and live `T3` GPU shader frame budgets.

Replaced: No existing runtime files or docs replaced; extends `docs/design/rothko-field-visual-surface-2026-12-21.md` pending convergence with the second independent design proposal (`opus`) and owner approval.

Undo: Revert this commit (`git revert <sha>`).
