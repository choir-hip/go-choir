---
date: 2026-12-28
title: Browse the Autopaper front while listening in Exact 3
class: orange
---
What: Simplex opens the signed-out front at /exact3/paper. The list follows
the latest prepared publication order independently of the listening queue.
A story opens in the existing reader. Back returns to the front and Radio
returns to the programme. Both screens share the player.
Why: Reading a different story previously required changing the selection.
Proof: The offline Chromium fixture opens Report 14 with Report 1 paused,
checks the same audio source and time, restores focus and a 900 pixel
scroll position, reloads the front and returns to radio. The build reports
155 warnings. Live navigation, changing feeds and phone behavior remain
unproved at commit time.
Replaced: Radio-only entry to the reader in the clean client.
Undo: Revert this change and republish the prior isolated preview.

Review follow-up. Scope the observed position to the navigation visit and
section. Discard the visit on return to radio. Hand focus to Radio on entry
and Simplex on return. The old build failed the focus-return check. The
suspected offset leak did not reproduce on Chromium, which adjusted the
offset on focus. The revised build passed 71 offline checks, including a
fresh visit after a deep scroll and the same playing element advancing
through the paper, article and browser Back. Chromium and WebKit passed
the separate local theme checks.

The retained paper scroller now owns its position. Remove the extra
relative scroll and saved offsets. Read the selected section and cursor
from the mounted paper entry while an article covers it. Previously the
covered section reverted to the first front and browser Back sometimes
moved the originating row. The old publication run stopped on its
position assertion before swapping. The new local build passed 90
Chromium checks including a mounted section row and deep section return,
plus 19 Bun tests. Mixed browser and application history remains open.
Undo by reverting and republishing the prior preview.

A listener can now choose the next item from a Paper listing while a
radio selection exists. Keep the current item and any existing episode
choice. Insert a labelled summary or headline for an unseen route. The
prior listing could only open the reader. Earlier items stay outside
this action. Ordering lasts for the current page session.
The old build timed out waiting for the control. The rebuilt Chromium
fixture verified a move, a single insertion, retained pause and section
address, and the new summary advancing before the earlier choice.
No account, native or live audio proof. Revert and republish to undo.

### Keyboard focus after queueing

Choosing Play next disables the action as it becomes Up next. Focus now moves
to the same story’s reading button on promotion or insertion. The old build
failed the Enter regression. The new build passed 102 offline Chromium checks
including active narration continuing on the same audio element, and 19 Bun
tests. Device accessibility remains unverified. Revert this focus change to undo.

### Queue from the open article

A resolved article with a matching Paper listing now offers the same queue
action as its row. Previously the reader had to return to Paper. The shared
action returns focus to Back inside the article. Direct links outside the
listing have no new queue action. This queues the existing excerpt or a
summary or headline, without adding full-article narration.

The previous build timed out looking for the action. The new build passed
104 offline Chromium checks and 19 Bun tests, including Enter, queue head,
duplicate prevention, no automatic playback and return to the deep section.
Native focus and live playback are unverified. Revert this change to undo.

### Play a Paper story immediately

Start the selected excerpt, summary or headline from Paper or the reader
without leaving the page. Keep the existing upcoming track when present
and insert a summary or headline otherwise. Share the start transition
with Radio and leave Play next independent of playback. Previously a
listener had to return to Radio and advance. The previous build timed out
on paper-play-9. Packaged and live checks pending. Revert and republish
the previous preview to undo.

Published 19180880bb (client identical to 0def002a3d) with
`scripts/publish-exact3-web`. All 25 Bun tests and 133 offline Chromium
checks passed. The static build reported 195 warnings. Public Chromium
and WebKit started two different summaries directly from Paper and the
reader at 375px, kept focus and the page address, and counted only the
first as Heard. These runs used the actual public feeds and models. See
live-pp-20261228.log and paper-play-20261228.* in
docs/evidence/exact3-clean-journey-2026-12-27. Run the saved script with
Node, FRONTEND pointing to the installed frontend and the full public
commit as its first argument. Excerpt and headline selection, phone
hardware and audible quality remain unverified for this path. Roll back
with `scripts/deploy-exact-web --site exact3 --rollback`.

### Index queue choices for Paper and the reader

The Paper view looked up history and upcoming items separately for every
story. Compute control labels in one route join and keep story buttons
mounted independently. Prefer the queued rendition when the listing has
changed. The action still checks the active queue at press time.
The 26 Bun tests passed, including counted route reads, history, current,
next, later, absent, headline and excerpt roles. See the public checks below.
Revert and republish the prior preview to undo.

### Preserve the open front during Radio refill

A short queue started the right excerpt but removed the focused Paper row
on background refresh. Retain the displayed front and section catalogue
during that visit, including a reader over Paper. Radio still sees new
stories. Release the retained front on exit or explicit front refresh.
See the public checks below. Revert and republish the prior preview to undo.

### Indexed rendering evidence

Under docs/evidence/exact3-clean-journey-2026-12-27, queue-index-20261228
records 100-story deep queue promotions on the previous build (pp), the
indexed build (ix) and the final retained edition. The masthead step (mh)
was checked separately. The lower-row-lookup finding disappeared. Both
engines kept scroll and focus. The two-frame samples overlap and establish
no user-visible speedup. Run the saved Node probe with FRONTEND pointing
to installed dependencies and packaged Web directories as arguments.

### Public checks at e7571286f6

scripts/publish-exact3-web verified the public Autoradio3 commit, 26 Bun
tests, 144 packaged Chromium checks and healthy Paper before and after
the swap. Web compiler warnings went from 195 to 186. Public Chromium
and WebKit checked themes, section navigation and immediate summary
playback from both Paper and reader. Simplex click to two animation
frames took 27–92 ms across ten desktop automation samples. These numbers
do not establish physical phone latency or a queue speedup.

See live-retained-20261228.log and paper-play-retained-20261228.log under
docs/evidence/exact3-clean-journey-2026-12-27. A background failure can
leave the retained edition visible until exit. Same-tick re-entry, reader
overlay during refill and physical device behavior remain unverified.
Undo with scripts/deploy-exact-web --site exact3 --rollback.

### Native queue lookup

Read the matched track with Array.at instead of a computed property.
Every index comes from traversing that same array. All 26 Bun tests passed.
The disposable domain-admission-20261228 probe and domain-before/after
logs in docs/evidence/exact3-clean-journey-2026-12-27 show the iOS check
passing only with extensionless imports, an internal helper and all audio
refused in the diagnostic copy. Android still refuses seek, scroll and two
background-image uses. The real audio imports still block native admission. The probe
never packages the diagnostic copy. Revert and republish to undo.

Public Autoradio3 commit 1a4883227b passed scripts/publish-exact3-web,
26 Bun tests, 144 packaged Chromium checks and Paper health on both sides
of the swap. Public Chromium and WebKit verified themes, Paper and reader
summary playback, including focus and Heard. Simplex click to two frames
took 30–63 ms in ten desktop samples. See live-portable-20261228.log and
paper-play-portable-20261228.log in the same directory. Undo with
scripts/deploy-exact-web --site exact3 --rollback.

### Share the actual source stage across host checks

The Web release and native checks now use stage-app.sh. This replaces
Web-only staging and removes the need to edit imports or hide an export
in a diagnostic copy. Queue tests go through the same fingerprint checks
as the client. The new export assertion failed first. All 28 Bun tests
then passed including a staged import and synthetic fingerprint admission. Web check
passed. Both phone checks reach the fingerprint FFT and refuse it.
Android also refuses fastSeek, scrollBy and two background-image uses.
Revert and republish to undo.

Public release 5d980fd025 passed 144 packaged Chromium checks and Paper
health before and after publication. Public Chromium and WebKit verified
themes, Simplex (29–64 ms to two frames), reader and Paper playback.
The release-source, live-source and paper-play-source logs dated 20261228
contain host results and public evidence. The integration tests now check
the complete summary fallback and scan staged inputs for relative .ts
imports. An injected side-effect import failed the scan in a disposable
copy. All 28 tests passed without that mutation. No phone build is claimed.
