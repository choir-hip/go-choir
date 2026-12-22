---
date: 2026-12-22
title: mesm-tts voice choice and browser speech adapter (no call site yet)
class: orange
---
What: Shared Exact code for self-hosted `mesm-tts`: `voice-choice.ts` (ten
voices, the listener's choice in `app:/data/voice-choice.json`, wiped at
sign-out, and a per-speaker resolver) and `mesm-tts.ts` (sentence joins and
levels, a cancellable player, a pinned asset list, and a WebAssembly and
WebAudio loader that reads only `/mesm-tts/`).
[MESM-TTS](../reference/MESM-TTS.md) gains build and quantization notes per
target.

Why: the owner asked to give users a choice of voice and to look into building
mesm-tts for other hardware (2026-12-22).

Proof: `bun test` in `mobile/AutoradioLab` (failure lists in
`voice-choice.test.ts` and `mesm-tts.test.ts`). A local run of the adapter
against the publisher's files at revision `40a3b2aa` synthesized with all ten
voices. Not proved: no page calls it, the assets are not deployed, no browser
or Exact web bake has run it, and nobody has listened to the Phonon voices fed
by the v3 front end.

Replaced: nothing.

Undo: revert the commit. A kept `voice-choice.json` is then unused.
