---
date: 2026-12-28
title: Verify selected excerpts in the isolated Exact 3 Web client
class: orange
---
What: The first journey uses a selected, fingerprint-matched MP3 cut and
revokes the previous object URL. Failure leaves a retry and the reader.
Why: Inserted ads shift the recorded position. Optional fields in live
metadata also caused a whole-list decode failure.
Proof: Eight Bun tests and 23 offline Chromium checks passed. See the
[logs](../evidence/exact3-clean-journey-2026-12-27/captures.sha256).
With 100 public front rows and 200 clip records replayed locally, the
retry state changed to one selected row and three upcoming with zero
external media requests. The synthetic 7.3-second shift matched within
0.2 seconds. Start, Pause, resume, end and replay used blob audio. A 200
reply to a range request produced no player. The build had 114 warnings.
Real podcast delivery, Safari, background controls, automatic handoff,
and seven narrated stories independent of clip supply remain unproved.
Replaced: Raw episode fragments in the off-route prototype only.
Undo: Revert the adapter commit. No live routing or account changes.

The follow-up captured hashes of the two transient public JSON inputs
and repeated the aggregate browser observation. Raw feed contents were
not retained in git. The 26-check browser run verified a new range request,
distinct object URL, active playback and elapsed time inside the new cut
after terminal refill. The unit run now checks active URL replacement
and a valid episode record missing its fingerprint.
