---
date: 2026-12-22
title: Reading voice picker in Settings, and Listen with a texture reference on Choir Desk docs
class: orange
---
What: Settings has a Reading voice screen listing the ten voices of `voice-choice.ts`, with accent and a checkmark; a choice is kept on the phone and wiped by sign-out. A Choir Desk document preview shows its `choir:desk:<path>` reference with a "Transcludable in Autopaper" badge, and has a Listen/Stop button that speaks a plain-words summary in the chosen voice through `mesm-tts.ts`. The adapter's `import()` is now made at run time, because the Hermes compiler rejects the syntax and the iPhone and Android bundles would not have built once the adapter was wired in.

Why: the owner, 2026-12-22: "i want to give users choice over which voice", and Choir Desk textures should be played by Autoradio and transcluded in Autopaper stories.

Proof: failure lists first in `voice-choice.test.ts`, `choir-desk.test.ts` and `desk-listen.test.ts`; on Exact Web, `choir-desk.test.contract` shows the reference and the "not available" notice, and the new Reading voice test in `voices.test.contract` passes (two older tests in that file fail the same way on the base commit). `desk-listen.ts` compiles with hermesc. Not proved: audible speech (the voice files are not deployed), Safari's tap-to-audio rule, any iPhone or Android build, and any deployed site. The badge states intent: nothing in Autopaper resolves a `choir:desk:` reference yet. The radio's own voice settings are unchanged and do not read this choice.

Replaced: nothing; the voice choice and the browser speech adapter had no call site.

Undo: revert the commit.
