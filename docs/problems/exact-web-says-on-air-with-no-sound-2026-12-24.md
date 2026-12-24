# Exact Web says "On air" and its clock runs when there is no sound

Standing: undecided | kind: happened | settled-by: a playback report from the owner's car on the deployed element route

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

Found in review and fixed before landing: the first item's reason was hidden
behind the next item's "Starting" for another minute; a slow voice was dropped at
60 s, so each try began from nothing; a speed change while the last audible words
played out failed the item; pausing the item after a failed one showed the old
reason in place of "Paused".

## Correction (owner, 2026-12-24): sound plays on the phone, not in the car

The report was not silence. On Android Chrome at `https://choir.news/exact/`
speech is heard through the phone's own speaker and not through the car, over
Bluetooth or USB. So the defect is output routing, not silence or a locked
element. The defects found above were real and stay fixed; they were not this one.

Speech was scheduled on a bare `AudioContext` connected to `ctx.destination`;
podcast items used an HTML `<audio>` element. The web app never calls
`getUserMedia`. [Chromium issue 40479730](https://issues.chromium.org/issues/40479730)
reports Web Audio going to the phone speaker while Bluetooth is connected.
**Not confirmed:** that an `<audio>` element reaches the owner's car. The owner
has been asked (for a podcast episode) and has not answered. On Android, speech
now plays through an element (the change entry of the same date).

## Remaining error

**The car is not known to be fixed.** It rests on the Chromium report and on the
ordinary behaviour of media elements, not on a test in a car. If speech is still
only on the phone, ask first whether a podcast episode is heard in the car: if
it is not, the cause is past the page (the phone's media routing).

A car's or headset's pause now stops speech and shows "paused". A podcast paused
that way still shows playing, as before this change. Next and previous buttons
in a car do nothing: no `MediaSession` handlers are set.

A voice that takes more than 120 s to load is dropped and begins again, so a
link slower than about 50 KB/s still never plays. A web page cannot see media
volume at zero or a muted tab, so it says "On air" for them.

Not handled: a Choir Desk "Listen" whose voice never arrives still depends on the
refusable timer; "previous" does not restart spoken words on the web (speech has
no seek).
