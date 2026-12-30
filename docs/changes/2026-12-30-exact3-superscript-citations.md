---
date: 2026-12-30
title: Render inline citations as bracketless non-wrapping superscripts
class: orange
---

What: Updated `mobile/Autoradio3/app.ts` (`presentBlocks` / `StoryRun`), `mobile/Autoradio3/desk.ts` (`documentPanels` / `Inline`), `mobile/Autoradio3/app.contract` (`reader-block-*` and `typed-prose`), and `mobile/Autoradio3/package-web.mjs` so resolved inline citations render as clickable bracketless superscripts (`1`, `2`, `12` with CSS `vertical-align:super;line-height:0;white-space:nowrap` on Web; Unicode superscript digits `¹`, `²`, `¹²` natively supported by Apple New York and bundled Noto Serif TTF on iOS and Android) inside a single inline `text` paragraph (`text role="button" press=...`). Trimmed trailing spaces before citations and inserted Unicode Word Joiner (`\u2060`) before citations and trailing punctuation and `\u2060\u202F\u2060` between consecutive citations so citations never wrap onto a new line away from their word. Preserved plain numeric `aria-label` (`Source 1 · ...`) and kept unresolved literal `[N]` brackets untouched.

Why: Inline citations previously rendered as bracketed buttons (`[1]`) inside a block container, which looked cluttered and could wrap onto a new line detached from the preceding word or punctuation.

Proof: `bun test mobile/Autoradio3/` passes (`171 pass, 0 fail`); `EXACT3=<pinned f8b8fc9bf6> bash mobile/Autoradio3/check-mobile.sh` passes across `web`, `ios`, and `android`; static Web `regressions.mjs` passes including computed superscript checks and an 8-width narrow viewport sweep (`316..390px`) confirming citations stay glued to their word and expand/fold on click; Chromium + WebKit `theme-check.mjs` and physical Android visual verification run in this wave.

Replaced: Bracketed `[N]` `button` children inside `box display="block"` in `reader-block-*` and `typed-prose`.

Undo: `git revert` this commit.
