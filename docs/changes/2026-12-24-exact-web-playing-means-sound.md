---
date: 2026-12-24
title: Exact Web says playing only while sound is made
class: orange
---
What: the browser deck says "starting" until a non-silent sample has begun to play by the audio context's clock, and again if that clock stops; the page shows "Starting" and the bar "STARTING", with Pause working. A spoken item's position is the share of its words whose audio has played. A sentence with words whose audio peaks under 0.005 is passed over; three in a row, or none audible, fail the item with a reason, never finished. No sound for 60 s, judged at each read of the state (no timer), fails it too; the reason shows on the page at once, and stays while the next item is starting. A voice still loading at 60 s is kept for the next try and loaded afresh only when it is late twice. An HTML audio item is "starting" until the element plays. The `<audio>` unlock WAV now holds samples.

Why: the page said "On air" and ran its clock with no sound (docs/problems/exact-web-says-on-air-with-no-sound-2026-12-24.md).

Proof: the whole AutoradioLab suite (3353 pass; one new test ran past its 5 s limit and passes, 27 of 27 in its file, with larger clock steps), the bar, bar-address and web-speed web contract tests, `deck-web-audible.test.ts`; a local web build in Playwright Chromium (Pixel 5) and WebKit (iPhone 13), normal, voice delayed 8 s and voice withheld: no "On air" before the first audible sample. The same check on choir.news/exact after the deploy of `420e80815`, normal and with the voice delayed 8 s, agreed. Not proved: a real phone. The owner's silent Android playback is not reproduced or explained.

Replaced: a wall clock standing in for audio; `why='playing'` from the start of loading; speech "seek", which moved the number and not the voice.

Undo: revert the commit.
