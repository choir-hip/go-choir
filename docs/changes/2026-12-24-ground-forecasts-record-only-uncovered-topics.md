---
date: 2026-12-24
title: a newsroom ground forecast records only the topics no open forecast covers
class: red
---
What: the front desk and each active beat record a ground forecast only for the
topics that none of their own open ground forecasts join. A settled, superseded
or expired forecast covers nothing. One forecast joins at most 128 topics; more
are split into several, each its own write, packed beat by beat and carrying only
the tags of the beats in it. A forecast's `created_at` is now the time it is
made (the start of the sweep that makes it); it was the start of the UTC day. Each pass that writes logs one line,
"newsroom ground priors", with counts and times.

Why: an open forecast counted only if its topics equalled the front desk's whole
list, so one new topic wrote a new forecast with an edge for every topic. Samples
of the Paper on 2026-12-24 show that write holding the only writer, so that other
writes waited 17 to 35 seconds
(`docs/problems/the-front-desk-forecast-is-rewritten-whole-for-each-new-topic-2026-12-24.md`).
Forecasts made on one day expire together, so without the bound the long write
would come back every two days. With one new topic per forecast, a day-start time
would let a capture from the same morning settle it as met.

Conjecture delta: what a ground forecast must keep is that every live topic is
covered, not that one forecast names them all. The readers match on any shared
topic. **Counts before and after 2026-12-24 are not comparable**: a topic was in
many overlapping forecasts of a desk and is now in one, so the share of forecasts met will
probably fall. The prior made from it is held between 0.66 and 0.95; at the floor
a routine addition still stays under the surprise threshold. Two more effects:
a source that mentions topics of two forecasts can cause one surprise cast for
each, routed by that forecast's tags; and each forecast settles as one
observation in desk trust and calibration.

Protected surfaces: learning records (ground forecasts, their horizon
settlements, and surprise casts, which read them). Stored forecasts are not
changed; open ones count as coverage until they expire.

Evidence class: local tests, shown to fail with these rules removed: coverage of
the front and of a beat, closed forecasts, dormant beats, the bound, and the time.
The stop on a cancelled context has no test. The cause was read live. Not proved: the effect on the Paper
(`docs/calibration/claims/20261224T1450Z-ground-forecast-stops-holding-the-paper-writer.md`).

Proof: on the Paper, from its boot at 16:49:48Z on 2026-12-24 for three hours, 26
forecast writes, the slowest 1.7 s (17 to 35 s before); claim
`20261224T1450Z-ground-forecast-stops-holding-the-paper-writer`, settled true. The
daily renewal at 00:00Z is not seen yet.

Replaced: `newsroomGroundPriorActive`, the exact comparison of topic lists, and
`ensureNewsroomGroundForecast`, which nothing called.

Undo: revert the commit. The old code then sees no forecast equal to the whole
list and writes one; the smaller ones settle at their horizon.

Heresy delta: discovered 1 (a forecast could be met by a source older than
itself), introduced 0, repaired 1. Remaining: a batch is still applied once to be
rolled back and once for real, both under the writer lock; and a forecast closed
on the day it was made is not replaced until the next UTC day, because its ID is
the same (nothing in production closes one that early).
