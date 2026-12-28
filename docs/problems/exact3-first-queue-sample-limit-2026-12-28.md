# The clean Exact 3 journey stops after five matches

Standing: built | kind: happened | settled-by: Autoradio3 domain fixtures and static Web build

The original feasibility fixture stopped after five matching stories. That leaves at most four upcoming entries even when the front has more. A repeated front route can also emit the same track twice. An invalid clip can displace a later valid candidate for its route and an empty interval falls through to the whole episode. These are prototype defects, separate from the shipped Exact 2 queue.

Exercise a front with more than eight matches, repeat a route and a clip identity, and include malformed bounds before a usable clip. Keep front order and all distinct matches. Recorded positions alone do not establish correct playback when ads shift. The prototype still needs fingerprint relocation, a source of narrated stories independent of clip supply, and continuous refill before a production cutover.

The seed task also ignores new results after startup. On transition below
seven upcoming tracks, refresh both public lists once. Append previously
unseen routes and clip IDs without replacing the active or heard rows.
Check that a second clip for an old story is ignored and that unchanged
results cannot cause a refresh loop. Supply can still be exhausted.

Review found three identity failures. A clip ID shared across routes can
hide an alternative clip on the second route. Replaying the last track
can duplicate its Heard key. A mismatched reader route still shows another
story under a warning. Test each boundary and retain separate dated logs.

A terminal advance had no successor and skipped the refresh branch entirely.
Start with one track, finish it twice with a new match on the second finish,
and require the new row to appear without replaying the finished item.

## Per-item playback failure list

The isolated browser probe proved a single matched blob can play. It injected
one fingerprint and would fetch every queued item if generalized directly.
Instead, verify only the selected item, carry the public fingerprint through
the queue, cancel stale work and revoke replaced URLs. Missing fingerprints,
an ignored Range request and unsafe sources must not fall back to episode
audio. A delayed first result cannot override Next. A paused clip must keep
its cut. Observe an inserted lead using generated non-musical audio.

Replaying the public 100-story and 200-clip metadata snapshot in Chromium
showed the source retry control with zero queued rows. Fifteen records
omitted first_frame_offset and eleven omitted bitrate_kbps. The matcher
already treats absent values as zero and refuses unusable rates. Match
these defaults at the Contract boundary, before per-item selection.

## 2026-12-28 removal and refill

Exact 2 radio.contract has radio-next-remove. The clean client only moves
or plays a row. Its additions filter checks tracks alone, so deleting a
row would immediately make it eligible for automatic insertion. The queue
needs to distinguish a listener removal from an unseen route.

Check removal during playback, focus on the adjacent story, explicit
re-add from Paper, unchanged refill, a changed clip ID for the same route,
and removal down to zero. Keep Heard, source and position independent.
This covers a single listening session. Reload persistence is separate.

### Immediate selection from Paper

Paper and the reader can move an item to the queue head but cannot start
it there. The missing action forces a round trip through Radio and Next.
Treat the existing queue promotion and the player transition as one choice.
Require immediate playback of a deep upcoming item and an unqueued section
story, preserving all other upcoming rows, retaining the open route and
keyboard focus, and recording only the item that actually sounded. Check
that Play next alone still leaves playback untouched. Device focus remains
unverified.

### Paper row work grows with queue depth

The pinned Web checker at 19180880bb reports lower-row-lookup. Every visible
row searches the history prefix and scans upcoming tracks again for labels.
The shared cause is deciding queue membership in the render loop. Require a
single queue traversal per join, constant-time row access, correct labels
when the queued version differs from the listing, and unchanged focus,
scroll and playback through queue edits. Check the diagnostic disappears.
This does not predict a device frame time.

### Radio refill unmounts an open Paper page

The short-queue excerpt fixture at 6fd83b0b9 played a verified 30-second
cut but failed focus on paper-read-1. Starting the excerpt calls retrySources.
The shared front immediately becomes pending, replacing the visible rows.
Keep a visit's displayed front and section catalogue across background Radio
refreshes, even when new stories arrive. Explicit refresh and a fresh visit
must see the latest feed. Require the same connected button, focus, correct
excerpt and headline labels, unchanged media request counts for narration,
and a newly supplied story available to Radio and on the next Paper visit.

### Initial front scroll setup

The first packaged run on 1a4883227b timed out at regressions.mjs:155
waiting for scrollTop 900 after the first Paper entry, before reader Back.
Six isolated repetitions found focus on paper-radio and retained 900 over
six frames. An unchanged full rerun and the release run both passed.
A late focus handoff or layout change could move the page. Neither cause
is established. Capture focus and dimensions at failure if it recurs.
