---
date: 2026-12-23
title: web speed control is the phone's, and speech pitch stays constant at every speed
class: orange
---
Standing: built | kind: happened | settled-by: lane web-speed-parity-constant-pitch `contract build app.contract` ([]), `bun test` in `mobile/AutoradioLab` and Exact Web `web-speed`, `android-controls`, `desk-stage` contract tests; listening proof on choir.news pending

What: The web-only speed preset row is removed from `radio.contract`; web and phone share the one speed toggle and drawer. `mesm-tts.ts` no longer resamples: a live speed change synthesizes the playing sentence again at the new speed and splices it in at the same fraction. `deck-web.ts` sets `preservesPitch` (and the vendor names) on HTML audio.

Why: Owner, 2026-12-23: "Web speed control should be same as mobile. Not a different component. And pitch should be constant regardless of speed".

Proof: the failure lists P1–P8 in `mesm-tts.test.ts` and W4/W6 in `web-speed.test.ts` pass. Not proved: how the splice sounds in a browser. The splice is by proportion of the sentence, so a word can be repeated or clipped, and the old audio is cut without a fade-out. Heart reaches only about 2.17× at setting 3×, which mid-sentence resampling used to exceed.

Replaced: the preset buttons, and the `playbackRate = new / synthesized` resampling of the 2026-12-23 web speed landing.

Undo: revert the commit.
