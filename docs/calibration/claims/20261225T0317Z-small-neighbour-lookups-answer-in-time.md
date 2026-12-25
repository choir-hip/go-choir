---
id: 20261225T0317Z-small-neighbour-lookups-answer-in-time
recorded: 2026-12-25T03:17Z
who: claude
kind: runtime
p: 0.8
settle_by: 2026-12-27T00:00Z
evidence_source: the "op=vector_neighbours shape=captures" lines of corpusd's journal on Node B after the deploy of the commit that adds this file
status: open
---
Neighbour lookups that name at most four captures no longer run out of time.
Baseline, 24 hours to 2026-12-25 03:16Z: the 57 of them that used the index or
ended partial took a mean of 4.4 s, and 8 of the 57 were partial. Test: over
the first twelve hours that begin ten minutes after corpusd restarts on that
commit, lookups with `ids` at most 4 and `state` approximate or partial have a
mean `ms` under 2,000 and at most 1 is partial, with at least 15 of them.
Fewer lapse the claim.
