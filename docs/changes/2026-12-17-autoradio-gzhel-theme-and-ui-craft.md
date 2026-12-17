---
date: 2026-12-17
title: Autoradio Gzhel signature theme and ceramic-editorial UI craft upgrade
class: orange
---
What: Added the bundled Gzhel theme (`mobile/themes/gzhel.json`, registered in `mobile/AutoradioLab/themes-bundled.ts`) with full light ("Porcelain & Cobalt") and dark ("Kiln Night") schemes passing AAA contrast, and created pure-Exact ceramic/editorial SVG ornaments (`mobile/AutoradioLab/ornament.contract`: `MastheadRule`, `CeramicDivider`, `OnAirPulse`, `SpecimenMedallion`, `SearchGlyph`) bound strictly to theme tokens and `th.reducedMotion`. Upgraded the Autoradio On-Air stage (`radio.contract`, `queue.contract`) into a glazed surface card with a top ceramic crest, live wave-diamond eyebrow, pull-quote spoken-sentence spotlight, sculptural cobalt Play/Pause tile, compact inline speed strip (lifting Up Next into view), numbered Up Next lineup, and framed provenance/clip/notebook/takes cards. Elevated the bottom glass lens (`bar.contract`), inlaid 3x3 launcher tray (`launcher.contract`), Autopaper masthead and lead band (`paper.contract`), grouped list elevation (`ui.contract`), and miniature porcelain Theme Gallery specimen cards (`settings.contract`).

Why: To elevate Autoradio's visual craft and tactile hierarchy across every theme while introducing Gzhel as a distinctive Russian blue-and-white porcelain theme and overarching editorial design inspiration, without adding any native Swift/Kotlin code or violating the no-pills/typography rules.

Proof: Verified locally via `bun exact.mjs contract build app.contract` (0 errors, compiler warnings reduced from 59 to 52), `bun test` in `mobile/AutoradioLab` (including new Gzhel AAA/light/dark/reduced-motion/immutability tests in `themes.test.ts`, `contract-design-rules.test.ts`, `contract-typography-rules.test.ts`, `symbol-platform.test.ts`, `build2-perf.test.ts`), Exact web contract tests (`themes.test.contract`, `pages-perf.test.contract`, `app.test.contract`, `bar-url.test.contract`, and all other web suites passing on `origin/main`), and repo gates (`check-entries`, `check-doc-standing`, `check-guest-security-epoch`, `check-autoradio-native-boundary`). Not yet proved on a physical iPhone/Android device build (handled in the integrated Mac build train).

Replaced: Plain double-1px black masthead bars, flat unframed Autoradio on-air text stack with sprawling speed control, basic flat theme swatch cards in Settings, and raw unframed Launcher sections.

Undo: Revert this commit (`git revert <sha>`); all changes are self-contained pure-Exact contracts, one bundled theme JSON, tests, and this changelog entry.
