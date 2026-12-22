---
date: 2026-12-21
title: Picture in Picture only where there is a picture, its failures said, and YouTube videos that start on one tap
class: orange
---
What: (1) The radio's `Picture in Picture` button now needs something to show: a story slide on the stage, or episode art held for the player (new shared field `pipArt`, resolved by the same plan and privacy rules as the window). An open window keeps `Close PiP`. (2) A failed start is said under the transport (`radio-pip-notice`); before, the bridge's answer and native's reason were dropped. (3) `RadioPiPController` answers a real playback time range while a start is pending. It answered `.invalid` ("no content") until the window was already open, and AVKit reads it before reporting PiP possible. The host layer is now 320x180 behind the app's content, where it was 1x1. (4) The YouTube address carries `autoplay=1&fs=1`, and the web view sets `mediaTypesRequiringUserActionForPlayback = []` beside the two media flags, for the video page and the radio stage. (5) One line under each player says how to get Picture in Picture (iOS only).
Why: Owner, 2026-12-21, on 1.1 in the App Store: the button showed on segments with no visuals and did nothing; a YouTube video took several taps to play and more for Picture in Picture.
Proof: Not yet proved on an iPhone (needs a TestFlight or device build): that the window now opens, that YouTube autoplays in the app's frame, and the two PiP routes in the hint. That the time range and the small host layer caused the dead button is a reading of the code against AVKit's contract, not an observation. Local: the `bun test` suite, `RadioPiPTests`, the contract build, the native-boundary and native-store checks.
Replaced: The button on every non-video segment and on an empty stage; the silent failure; the second tap inside YouTube's frame.
Undo: Revert this commit.
