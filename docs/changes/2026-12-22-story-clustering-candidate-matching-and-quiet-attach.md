---
date: 2026-12-22
title: An incident the paper already holds as a story is fed or attached, not opened again
class: orange
---
What: the event layer's one Jev call now also offers the computer's recent live
stories (the newest 60 written in the last 72 h) and asks, for each waiting capture, which of them already reports its
incident. A match at 0.92 or above is kept on the membership and the event
(`matched_story_doc`). When no member of an event already belongs to a story,
the Capture Router reads the matched story again and acts on it: a feed when the
event brings a capture whose origin and outlet the story both lack (a new outlet
reprinting a held wire is not one), otherwise a quiet attach with no Texture
wake. It does not open a second story for an event whose match still passes that
read. What a story holds is what it was opened with or fed, plus what its current
revision cites. Only this owner's and computer's live, publish-auto, admitter-opened
stories are offered or matched, and only when no owner-private label beyond the
four a publish-auto story carries is on the opening Cast. What Jev is shown of a
story (headline, main point, lede) comes from that opening Cast alone, which does
not change: the document's title and its revisions are never read for it, so a
later private, unrecorded or tainted revision cannot reach the call. Each
candidate is a fixed number of point reads however long the story's history is.

Why: the live paper carried two front stories for one Hokkaido earthquake. The
router knew a story only through captures it had disposed of itself, so a second
event sharing no capture with the story opened another.

Proof: not proved on staging. Local `-race` tests cover the duplicate (reprints
attach quietly, new origins feed, an unrelated incident opens), the scope fence,
a cited outlet, an opening Cast from mail refused, later revisions (private,
unrecorded, a carried-forward private headline, 201 unrecorded ones) never
reaching the call while the story stays offered, candidates built with no
revision readable and no world-machine scope loadable, stories behind newer
non-story documents, a tentative event join keeping its story match on the
membership, and that offering stories never splits a flush. Not measured: how
often Jev matches correctly on live text, the added input tokens and cost per
flush (a second question per capture), how often stories are left out for lack
of room (logged as `stories_left_out`), or the time the candidate read takes on
the Paper VM. Known limits: Jev sees a story as it was opened, so an incident
whose account has since moved far from its opening may not be matched and can
open a second story; a story not written in the last 72 h is not offered, nor
one past the newest 60; a match kept on a tentative member does not steer that
member's event; two duplicates that already exist are not merged; a wrong match
at 0.92 puts a distinct incident on the held story instead of opening its own.

Replaced: the rule that only capture dispositions connect an event to a story.

Undo: revert the commit. `matched_story_doc` fields already written are ignored
by older code; feeds and attachments already made stay.
