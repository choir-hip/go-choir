---
date: 2026-12-30
title: Use the kernel reader for host projections of newsroom records
class: red
---
What: Beat, Front and Capture host helpers override an inherited desk
reader while projecting or validating records. The cell retains its desk
reader. Failed cursor, channel and record loads log the stage, desk and
run before returning an inert reduction.

Why: On Paper at 22:17 UTC on 6c468cb1bb, beat:offbeats had 23 unread
publications and cursor zero. Runs b7f23b8a and 9134c27a saw empty records.
The gate refused a Texture document read as desk:beat. Declaring the
kernel only when no reader was present left the live desk in charge.

The end-to-end Beat cell also exposed a second refusal. The semantic
validator treated beat-host:offbeats as an unknown agent before the
address resolver ran. Earlier tests entered commitTray after that check.
Recognize newsroom and Capture host inboxes as report destinations only.
ResolveAddress still checks that the sender owns that exact route.

Protected surfaces: Host projection, report validation and inbox consumption.
No changes to guest grants, publication checks or gate policy. No new
heresy. Guest security epoch 137 excludes older release-bound snapshots.

Proof: Exercise choir.Records() through desk cells and verify direct document
and revision reads still fail. Live ordering remains unproved until CI and
a Paper publication traced through Beat and Front to choir.front_edition
(claim 20261230T2225Z-k27-newsroom-host-projection-reader).

Replaced: Conditional reader declaration and silent reduction failures.

Undo: Revert the runtime change while retaining the monotonic security epoch.
