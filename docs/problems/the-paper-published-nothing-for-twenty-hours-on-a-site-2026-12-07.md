# The paper published nothing for twenty hours after it moved to a site (2026-12-07)

Standing: governing | kind: happened | settled-by: a story published by the paper while it is placed on a site, in a deployed proof, and a detector that alerts within the hour when the paper stops publishing

## Problem

The paper (the platform computer that runs the Autopaper pipeline) was
cold-moved from home to the site on 2026-12-06, 06:31 to 06:39 UTC. From
that moment it published nothing. The owner noticed on 2026-12-07 at about
03:05 UTC, from the front page's "last updated 20 hours ago". No check, no
probe and no agent had noticed.

## Evidence (read on the hosts, 2026-12-07 03:09 to 03:15 UTC)

- The public front route's newest `updated_at` is `2026-12-06T06:30:18Z`.
- Home's controller log: the move to the site was requested at 06:31:16 and
  its receipt reads `moved` at 06:39:10.
- The gateway log: the paper made 21,120 successful model calls in the
  26 hours before the reading and 526 in the last hour, none failing. It
  was not a model, token or quota problem.
- The paper's console on the site, in the five files it still holds (about
  the last four hours): 185 lines `story publish: ... failed and stays a
  gap ...: /internal/platform/texture/publications: status 403:
  {"code":"relayed_publication_unsupported"...}` over 83 distinct stories;
  296 lines `story verdicts: ... not published; their citations stay
  pending in the overlay: /internal/platform/support-verdicts: ...
  "service_restricted" ... this route is not relayed to home`; 31 lines
  `story analysis: ... /internal/platform/story-entities/candidates: ...
  "service_restricted"`; and no line `story publish: ... published`.
- The same console on home, from before the move, holds 161 `published`
  lines in a comparable span.
- Home's count of stories wanting a vector stopped at 54,890 at about
  08:00 UTC on 2026-12-06 and has not moved since.

## Cause

A computer on a site reaches home's services through the site's relay,
which carries an allowlist of routes (`internal/siterelay/routes.go`). The
publication route is refused there by rule: home's publish path fetches the
document and revision from the publishing computer's own address, and home
could not reach a computer on another site when the relay was built
(`internal/guestident/guestident.go`, `PublicationRefusalMessage`; the
change record of 2026-12-03 names it as a residual). Two more routes the
pipeline needs, the support verdicts and the entity candidates, are simply
not on the allowlist.

So the refusal was known, written down, and typed. The move went ahead
anyway because nobody put the two facts together: the paper is the one
computer whose purpose is to publish.

## Why it was not noticed for twenty hours

1. **The move's proof stopped at "it runs".** The lead (this agent) read the
   receipt, the health answer and the paper's model calls after the move,
   recorded "the paper is on Node A" in the mission file and the system map
   (`3ae695edc`), and did not check the one outcome that matters: a story
   published after the move. The forecast entered before the move was about
   the pause, not about publishing.
2. **The move's preflight checks the host, not the computer's work.** It
   proves the release, the space and the fence. Nothing asks whether the
   destination can do what this computer does.
3. **The liveness probe measures activity, not outcome.** It alerts when the
   paper makes no model call for 30 minutes
   (`scripts/paper-liveness-probe.py`). The paper made 520 an hour while
   every publish was refused. The hourly status report counts calls,
   spending and searches; it has no line for publications.
4. **The refusals were logged only inside the guest's console**, at normal
   priority, on a host nobody was reading. A 403 with a typed code, 185
   times, raised nothing.
5. **The lead worked on other stations for twenty hours** and ran no
   end-to-end read of the product in that time. The owner looked at the
   front page; the lead did not.

## What was done

- 2026-12-07 03:11 UTC: the lead started a cold move of the paper back to
  home. It took three attempts, and two of the failures were the lead's:
  1. The first was nine minutes into its warm copy when the deploy of
     `b81949781` restarted home's controller (03:20:41). The lead had
     started a move knowing a deploy was about to follow main's CI run. The
     paper never paused; the row read `holding@hold`.
  2. The second, a `resume` with the busy override (the owner's word of the
     same hour is in the mission file), was called with a 60-second client
     timeout. `resume` answers only when the move ends, and an act whose
     connection is lost stops at its next step (docs/reference/COLD-MOVE.md).
     It stopped just after the hold (03:23:47), leaving the paper stopped on
     the site with its image aside.
  3. The third `resume` was started at 03:24:14 on home itself, detached,
     with a two-hour limit. The paper is paused while its image is copied.
- A design was commissioned (`docs/design/the-paper-on-a-site-2026-12-07.md`,
  in a lane): a complete audit of every route a computer calls on home
  against the relay's allowlist, of everything home initiates toward a
  computer, the fixes in order with publishing first, a publication
  freshness detector, and a preflight that refuses to move a computer to a
  place where it cannot do its work.

## Belief

- The paper cannot live on a site until publishing, the verdicts route and
  the entity candidates route work for a relayed computer. Every other
  computer on the site has the same limit: none of them can publish.
- The stories written in the twenty hours are held in the paper's own
  store as gaps. Whether they publish by themselves once the paper is home
  is not known yet.
- The planned home switch does not depend on this (after it, the paper is
  on home again because home is Node A), but "both hosts functionally
  equivalent" does.

## Rules taken from it

- A move, a deploy or a restart of the paper is proved by a publication
  made after it, read from the public front route, not by health, a
  receipt or model calls.
- A typed "not supported yet" refusal on a route is a blocking precondition
  for any act that would put a caller behind it. Before moving a computer,
  read the relay's refusals against what the computer does.
- The paper has an outcome detector: its newest publication's age, read on
  home with no live session, alerting within the hour.

## Remaining error

- Whether the held stories recover, and how many are lost.
- The paper's snapshots are refused inside the guest for lack of space on
  its data volume (`snapshot refused ... free space 39 GB ... under the
  87 GB this capture needs`): 27 times in the site's console and 29 times in
  home's console from before the move. It predates the move and is a
  separate problem: the paper has not taken a snapshot in at least a day.
- Whether anything else was refused in the hours the console no longer
  holds.

## State

The paper is on Node B (home) again. The third attempt of the move back
completed at 03:46 UTC on 2026-12-07 (placed `node-b`, epoch 3, image
checksum verified; the copy took 18.7 minutes). The paper was paused from
about 03:24 to 03:46 UTC.

Proof by publication, which is the rule this record sets: the paper's
sources polled again from 04:06 UTC, its first model call was at 04:07, and
at 04:10:01 UTC it published a story (version 21 of an existing story). The
public front route then showed `updated_at` 2026-12-07T04:10:01Z as its
newest, the first value newer than 2026-12-06T06:30:18Z. No relay refusal
is logged since the start on Node B. Nothing was published for 21 hours
and 40 minutes.

The restart was a crash restart (a move carries no planned marker): about
1,400 open rounds were closed as interrupted, and 64 source poll wakes
queued before the boot were dropped and their schedules re-armed, as the
restart rule says.

Not recovered: the stories whose publication was refused on Node A (185
refusals over 83 stories in the four hours of console that were read; the
whole count over the twenty hours is not known) are not retried. A refused
publication is not retried by the guest, so each of those stories is
published only when it next gets a revision. Their text is in the paper's
own store and is not lost. No bulk publish was run (the default in
`docs/design/the-paper-on-a-site-2026-12-07.md`).

Still open: the paper's snapshots are refused inside the guest for lack of
space, which is older than this incident and has its own record to be
written; the detector, the publish path from a site, the story routes and
the move's preflight refusal are built and in review, not landed. Until
they are landed and proved on the drill account's computer (move to the
site, publish, read the public route, move back), the paper does not go to
a site again.
