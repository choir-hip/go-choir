---
date: 2026-12-17
title: Strip and normalize citation marks in radio display and speech
class: orange
---
What: Shared Exact function `stripCitations` in `mobile/AutoradioLab/citation-text.ts` removes citation markers from radio copy and cleans the spacing they leave (`"2027 [1] [2]."` -> `"2027."`, `"2027 ."` -> `"2027."`), preserving newlines and legitimate bracketed prose. It is wired into `story-text.ts` `storyParagraphs` (paper stories and desk candidate text), `radio-bridge.ts` `listenWords` (reader/mail Listen), `programme-model.ts` `entryFrom` and `runsheet-entries.ts` `heldStory` (run sheet text, with `cites` metadata untouched), and `radio-runtime.ts` for every speech `DeckItem` handed to the deck, so both the displayed on-air sentence and TTS text are clean. `radio-follow.ts` `normalised()` ignores spacing before closing punctuation so reader sentence follow still matches.
Why: Mission K12 Station A2 and `docs/problems/the-radio-shows-citation-marks-and-seems-to-speak-them-2026-12-10.md`; the paper path kept `[n]` marks in `payload.text` handed to the deck, while the reader Listen path had already dropped the source_ref node and left a space before punctuation.
Proof: Lane `bun test` in `mobile/AutoradioLab`: 2096 pass, 0 fail across 115 files, including `citation-text.test.ts` C1–C11; `contract build app.contract` succeeded (warnings only). `test web` passed all contract tests except `paper.test.contract` (6) and `voices.test.contract` (1), which fail identically on clean HEAD with these edits reverted. Not yet landed, CI-verified, or proved on a device/staging.
Replaced: the unnormalised paper/reader strings passed straight to the radio runtime deck handoff and stored in generated run-sheet entries; the Swift `ChoirText.strip` remains untouched as native voice code.
Undo: `git revert` this commit; no stored data or schema is migrated.
