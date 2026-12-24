---
date: 2026-12-24
title: Android web speech plays through an audio element, so it can reach a car
class: orange
---
What: on Android browsers only, Exact Web speech (the radio, Choir Desk Listen, the voice sample) is WAV blob URLs on an HTML `<audio>` element behind the `MesmAudioOutput` seam (`createSpeechOutput`, `mesm-tts.ts`). The radio shares the podcasts' one element; Listen and the sample use a second. The first sentence is its own file and each later file joins what was ready. "On air" and the position come from the element's clock, `playbackRate` stays 1, every URL is revoked, and a pause from the car or the system shows "paused". iPhone, iPad and desktop keep WebAudio. No switch: the user agent decides, in `speechPlaysThroughElement`.

Why: the owner hears speech on their Android phone's speaker but not in the car over Bluetooth or USB. Speech was on a bare `AudioContext`; Chromium issue 40479730 reports Web Audio staying on the phone speaker while Bluetooth is connected. A `MediaStreamAudioDestinationNode` was not used: it still depends on the context.

Proof: failing tests first (E1 to E11 in `deck-web-audible.test.ts`, W10 in `deck-web.test.ts`, the file and second-element tests in `mesm-tts.test.ts`), then the whole AutoradioLab suite (3386 pass, 0 fail, 161 files) and the Exact web tests `bar`, `bar-url`, `web-speed` (13 pass). In a local build with the real voices, headless Chromium with a Pixel 7 user agent: no AudioContext made and no source started; speech on the element, past several sentences and two items with no new tap; pause, resume, speed, next and a paused-from-outside element behaved; a podcast (feed and audio stubbed) played after speech on the same element and speech after it; the voice sample and Listen used the second element and Stop cleared it. Gap between files: 9 to 37 ms within an item, 284 to 333 ms between items. Desktop Chromium and WebKit (iPhone 14, iPad Mini) still used WebAudio. **Not proved:** that the car plays it, any real Android phone, screen-off, Bluetooth buttons, or staging.

Replaced: WebAudio speech on Android web.

Undo: revert the commit.
