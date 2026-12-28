---
date: 2026-12-28
title: Exact 3 listening controls
class: orange
---
What: Shared Exact controls restart the current item, seek backward or forward
15 seconds and cycle the playback rate from 1 through 1.25, 1.5, 2 and 0.75.
Keep the same verified cut or narration and the current pause intent.
Why: The first listening journey lacked the controls in the Autoradio 1 spec.
Proof: The original Web build lacked Previous. The first implementation
changed the clock without moving the audio because Exact skips hidden media
targets. The Chromium regression checks the actual paused element and position.
Live playback, screen-reader use and native builds remain unproved.
Replaced: Play and Next alone in the clean shared client.
Undo: Revert the transport commit. Public routes are unchanged.

The follow-up offline Chromium run passed 49 checks (transport-active-20261228.log), including seek, speed and Previous during active playback on the same element, and fresh verified audio via Play after a paused refusal. Live and device behavior remain unproved.

The offline Next-during-verification fixture holds the first episode request
until a second verified cut plays. After cancellation or an ignored Range
response, the second element stays connected and advances with the second
title and On air status. All 50 checks passed in Chromium on the retained
transport build (next-pending-20261228.log). This does not distinguish
browser cancellation from delivery of the stale response. Revert the fixture
commit to remove that check. No change to production playback.

Persist radio speed as a local Exact setting. Previously a fresh radio
document reset it to 1× even when replay within the page kept 1.5×.
The added test failed on the previous build and passed on a new verified
clip after reopening. The new page created no audio or episode request
before Play. The full offline pass included temporary front scroll tracing.
No listening history or playback intent is persisted by this change.
Undo by reverting and republishing the prior preview.

Play next moves an upcoming story ahead of the other upcoming rows.
Previously Play now skipped earlier choices and interrupted the current
story. Keep the existing track IDs and move focus to the moved story's
Play now action. This is session-only ordering. The old build timed out
looking for the action. The new static build passed 94 offline Chromium
checks, including the same advancing audio node, keyboard focus, exact
nine-row order, history, Next and refill. All 19 Bun tests passed.
Live playback and native devices remain unverified. Undo by reverting
and republishing the prior preview.

Public preview 2599be66f4 served the clean client on December 28. In
a signed-out desktop tab, Play next moved the Nairobi Christmas market
story from second to first, kept the Cuba story second and the third
story in place. The count stayed 99 and focus moved to the Nairobi
Play now button. Radio remained idle. This was a pointer action, not a
keyboard activation test. The advancing audio proof used the local fixture.
[Publication and browser checks](../evidence/exact3-clean-journey-2026-12-27/live-next-20261228.log).

### Remove from Playing Next

Each upcoming story now offers Remove alongside Play now and Play next.
Previously a listener could only start or promote a row. Removed routes
stay out of automatic refills for this session, including a changed clip
for the same story. Explicitly adding from Paper restores the story as a
summary or headline. The last removal replaces the queue heading with
Browse Paper. Keyboard focus follows the nearest remaining row or that
button. There is no change to Heard or the playing item.

The prior build timed out looking for the removal control. The new build
passed 21 Bun tests and 113 offline Chromium checks including playing
audio, adjacent focus, exhaustion, refill and explicit re-add. See the [recorded checks](../evidence/exact3-clean-journey-2026-12-27/remove-20261228.log).
Native focus remains unproved. Reload starts a new session and clears removals. Revert the queue
change and republish the previous preview to undo it.

At 15:25 UTC [the preview](../evidence/exact3-clean-journey-2026-12-27/live-rmq-20261228.log)
served 2255530110. Both Paper health checks passed. In clean 375-pixel
Chromium and WebKit sessions, Enter on the second Remove control reduced
99 upcoming stories to 98. Both retained the selected title, exact order
of surviving IDs and successor focus without starting audio.
[Output](../evidence/exact3-clean-journey-2026-12-27/remove-live-20261228.log).
Repeat from the repository root with FRONTEND pointing at the installed
frontend directory. Copy [the probe](../evidence/exact3-clean-journey-2026-12-27/remove-live.mjs.txt)
to a temporary .mjs file and run with Node, then repeat with THEME_BROWSER=webkit.
It requires three upcoming rows. Playback during removal remains fixture proof.

### Read an upcoming or heard story

Titles in Playing Next and Heard now open the selected article. Previously
they were plain labels and a listener had to find the story elsewhere or
start it. The reader receives the chosen clip version and keeps its own
route as playback advances. Back looks for the same track ID in the
current queue or Heard and otherwise focuses the on-air reading action.

The prior build timed out on the missing upcoming title control. All 21
Bun tests and 118 [offline Chromium checks](../evidence/exact3-clean-journey-2026-12-27/read-queue-20261228.log)
passed. A later story stayed open across automatic advance and Back found
its shifted row. Browser Back from Heard preserved the paused player and
position. Physical devices and live automatic advance remain unverified.
Revert this change and republish the previous preview to undo it.

Public preview bfb9c4c1b7 passed 118 offline Chromium checks and 21 Bun tests.
Chromium and WebKit both resolved a queued story on choir.news/exact3/,
returned focus to the row and preserved selection and count without autoplay.
See live-read-rows-20261228.log and read-queue-live-20261228.* in the clean journey
evidence. Live automatic advance and physical devices remain unverified.

The reader-handoff-20261228.log follow-up exercises the same packaged
5b4db32984 build against a long article. Chromium kept the article mounted
at its scrolled offset through automatic advance. Back followed that story
to the on-air reading control. A separate advance moved a Heard story down
one row and Back followed its identity. All 127 offline checks passed.
This extends test coverage only. Revert the harness change to undo.

### Radio alignment and speed announcement

Include the masthead padding in its width. Align Playing Next and Heard
headlines with their metadata, remove ineffective flex alignment from the
Simplex button and announce 1× as normal speed. The saved radio-layout-20261228 probe measured
16px of overflow before the fix and none afterward in Chromium and WebKit.
The playing-bar-20261228 log records 144 packaged Chromium checks including
the persistent Paper button during playback (44px content plus borders).
Both logs are in docs/evidence/exact3-clean-journey-2026-12-27. Revert and republish
the previous preview to undo.

### Apple excerpt handoff check

Run apple-cut-20261228.sh.txt under docs/evidence/exact3-clean-journey-2026-12-27
from the lane root under the Mac build lock with EXACT3 pointing to the
pinned checkout. It uses a temporary home, the existing Web noise fixture,
the real Swift decoder and the pinned Apple player URL method. Selected
output in apple-cut-20261228.log records one read, a 7.3 second shift
and 30.093 seconds of media. The raw file address and discarded app
address were refused. This replaces an assumption about path support.
No real network, audible playback or device proof. Revert the check to undo.
