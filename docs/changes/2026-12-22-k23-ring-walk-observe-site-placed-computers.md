---
date: 2026-12-22
title: the ring walk observes computers placed on a site
class: red
---
What: home's ring walk asks a site about the computers placed there, over the
signed `status` instruction; the site reads its guest's `/health`, appender
wedge included. R0 and R5 always list such a computer and close only while it is
seen healthy on the release. In other rings it is listed once seen on the
release. The walk never wakes, enrolls or refreshes it. A held or divergent one
keeps R0 or R5 open. During a rollback every computer of an opened ring is
listed, and one that is unseen or names no release keeps the rollback
incomplete. A 200 `/health` that is cut off or not a JSON object is no answer,
for home's computers too. Local and site probes share one 25s tick deadline, and
the site endpoint lookup follows its caller's cancellation.

Why: d@e, R0's only member, runs on node-a and was skipped, so no walk could
finish and the rollback baseline stayed at a 2026-12-07 release. See
[the problem record](../problems/ring-walk-r0-skips-site-placed-dae-freezing-rollback-baseline-2026-12-22.md),
which also lists what is left: no return of a site computer on a rollback.

Proof: local -race tests pass. On staging, after `e1d4d29e8` deployed and d@e
cleared its spent apply, walk `walk-9m9xf2g1dfm0-1797945770` completed (R0
clean 2026-12-22T13:33:58Z) and `ring-walk.json`'s baseline moved to
`e1d4d29e8f6b`.

Replaced: the skip of every non-active computer this host does not serve.

Undo: revert the commit.
