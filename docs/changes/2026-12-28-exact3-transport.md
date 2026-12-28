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
