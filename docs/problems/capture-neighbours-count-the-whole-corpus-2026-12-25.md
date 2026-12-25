# A neighbour lookup counts the whole corpus to choose a method

Status: fixed in the change that adds this file; not proved live yet.

## Problem

`CaptureNeighbours` counts the vectors of the scope that pass the eligibility
predicate, and only then decides between an exact read and the index. The
predicate is a lookup in `og_objects` for every row. A research brief asks
with no day window, so it counts every capture of the paper, and its 8 s
deadline ends before its answer: the brief goes to the desk without its
neighbours, and is counted as failed.

## Evidence (read only, Node B, 2026-12-25)

- Paper console 03:09:42Z: `research digest: the vector neighbours were not
  readable: ... context deadline exceeded`; the brief: `ms=8011 ...
  outcome=failed reason="the 8s deadline passed" digest_degraded=neighbours`.
- corpusd's journal, 24 hours: 1,582 lookups. Of the small ones (at most four
  ids, the shape of a brief) 8 ended partial at a mean of 8.2 s and 49 used the
  index at a mean of 3.7 s. Of the event flush's, 88 ended partial at a mean of
  12.9 s and 690 used the index at a mean of 4.2 s.
- The statements by themselves, on the live database: the count with the
  predicate over the paper's 445,309 rows 5,945 ms; the count without it 93 ms;
  the index's answer for two captures 906 ms. Over three days (18,229 rows):
  333 ms with the predicate, 27 ms without; the exact read of 28 captures
  634 ms.

## Belief and remaining error

Eligible rows are never more than the rows of the scope, so a small plain
count is always an exact read. The other way the choice can differ, on purpose:
a scope past the exact bound only because of ineligible rows is answered by the
index, and says `approximate`, where it was read exactly before. The worker's
sweep removes ineligible rows every pass, so such a scope lasts minutes; the
index drops the ineligible candidates it meets and never returns one. When it
leaves a list short, the predicate's count is asked once, and the short lists
are read again exactly.

That count stops at the exact bound of eligible rows, not of rows read: a scope
that is large and almost wholly ineligible is still read whole, after the index
read. It is the old cost, in a case the sweep ends.

Not explained by this: the 88 partial flushes also wait on a busy disk (a
restart's first flushes name hundreds of captures), and most empty answers of
02:40Z to 03:12Z had another cause, captures with no vector yet
(`docs/problems/corpusd-story-search-returns-nothing-2026-12-25.md`).
