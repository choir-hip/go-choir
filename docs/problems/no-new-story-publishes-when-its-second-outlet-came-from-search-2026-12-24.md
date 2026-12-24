# No new story publishes when its second outlet came from the router's own search (2026-12-24)

Standing: governing | kind: happened | settled-by: a Paper boot whose `paper funnel:` line reads `first_published` above 0 and whose console has no `is not admitted as publish-auto` for a router-opened story, whatever the reason. Fix in a lane, not deployed.

## Problem

The Paper opens new stories and publishes none of them for the first time.
Every attempt that passes the citation, outlet and headline holds is refused by
the disclosure gate as `owner_private:capture`. Texture is told its story was
held, revises it, and is refused again.

## Evidence

Read only, the live Paper's console on Node B (five rotated files, about 07:30Z
to 10:13Z on 2026-12-24, three boots) and the graph database.

- All nine `paper funnel:` lines from 07:45Z to 10:08Z read `first_published=0`,
  while `texture_started` reached 7, 23 and 4 in those boots.
- `is not admitted as publish-auto` is logged 205 times. Every one gives the same
  reason: `capture ... names no source in the arrival records`.
- Those lines name 106 distinct captures. All 106 have `source_id` `web:read` in
  their stored record: pages the host read itself, none from a poll.
- One story (`b7a23b9b`) was refused 14 times between 09:32Z and 10:12Z.
- By code: `openStoryFromRouter` names every member of the event as the Cast's
  captures. `castCaptureSources` resolves a capture only through an arrival
  record, and only a poll writes one. A page found by the corroboration search
  goes to the event layer through `enqueueEventCaptures` with no arrival record.

## Belief

A new story needs two independent outlets, and the router's search usually
supplies the second, so the search that makes a story eligible is what makes it
unpublishable. The admission walk was written when management opened stories
from arrivals; the Capture Router (2026-12-22) replaced that and the walk was not
changed.

## Remaining error

- When first publications stopped is not known: the console before 07:30Z is
  gone. The change log of 2026-12-23 gives 7.5 an hour on an earlier build.
- A story opened by a management task on a page Research read is still refused.
- Texture is told of a hold it cannot repair and spends turns on it. Not fixed.
- The search is often not sent at all: 345 lines in about 45 minutes read
  `no verified public capture title for corroboration search query`. Not
  investigated.
