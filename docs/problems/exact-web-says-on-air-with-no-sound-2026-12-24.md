# Exact Web says "On air" and its clock runs when there is no sound

Standing: undecided | kind: happened | settled-by: a playback report from the owner's Android phone on the deployed fix

## Seen

The owner reports that on Android Chrome at `/exact/` playback advances with no
sound.

## Found

An investigation could not reproduce silence in emulated Chromium or WebKit
(both gave healthy samples). It did find that the page claimed playback without
sound:

- `deck-web.ts` set `why='playing'` and started a wall clock before the voice
  files were fetched, checked, compiled or run. With an 8 s model delay the page
  showed 0:00 to 0:08 with nothing scheduled.
- The 60 s deadline in `mesm-tts.ts` is a timer, which Exact Web can refuse, so
  a stalled fetch could wait for ever.
- Non-finite samples became silence and an empty result was skipped; either
  ended as `ended`, journalled finished and rendered.
- The WAV that unlocks the shared `<audio>` element had no samples. Playwright's
  WebKit cannot decode it ("Media failed to decode"). Whether this ever kept a
  real phone's element locked is not known.

## Belief

The defect above matches the report's symptom: a slow or failed voice looked
like silent playback. Fixed in shared code (see the change entry of the same
date).

## Remaining error

**Silence on a real Android phone is still unexplained.** Nothing here shows the
phone was waiting on a voice. A web page cannot see media volume at zero or a
muted tab, so those stay possible and the page will say "On air" for them. If the
phone now says "Starting" or gives a reason, that names the failure; if it says
"On air", moves and is silent, the samples reached the browser's output and the
cause is past it.

Not handled: a Choir Desk "Listen" whose voice never arrives still depends on the
refusable timer; "previous" does not restart spoken words on the web (speech has
no seek).
