# Exact Web says "On air" and its clock runs when there is no sound

Standing: undecided | kind: happened | settled-by: a playback report from the owner's Android phone on the deployed fix

## Seen

The owner reports that on Android Chrome at `/exact/` playback advances with no
sound.

## Correction (owner, 2026-12-24): the car's volume was down

The owner first said speech played on the phone and not in the car, over
Bluetooth or USB, then found the car's volume turned down. With it up, a test
page's Web Audio sound, made the way the site makes speech, plays in the car. So
Android playback was not broken there. The defects below were found on the way;
they were real and stay fixed. A change that moved Android speech to an `<audio>`
element was built and dropped (`e2da27e67`, never on main).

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

Found in review and fixed before landing: the first item's reason was hidden
behind the next item's "Starting" for another minute; a slow voice was dropped at
60 s, so each try began from nothing; a speed change while the last audible words
played out failed the item; pausing the item after a failed one showed the old
reason in place of "Paused".

## Remaining error

A voice that takes more than 120 s to load is dropped and begins again, so a
link slower than about 50 KB/s still never plays.

A web page cannot see media volume at zero, a muted tab or a car's volume, so it
says "On air" for them.

Not handled: a Choir Desk "Listen" whose voice never arrives still depends on the
refusable timer; "previous" does not restart spoken words on the web (speech has
no seek).
