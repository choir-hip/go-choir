# The story half of the vector search returns nothing since 2026-12-24 13:10Z

Status: fixed in the change that adds this file; not proved live yet.

## Problem

On Node B, `SearchVectors` waits until its deadline for published stories and
gets none. Each ranked capture search therefore takes 3.8 s in place of about
0.3 s, says `vector_state=partial`, and Choir's own stories are never found by
meaning (`published_ask.go` reads the same list).

The worker beside it reads whole tables to find a handful of new stories, and
does so again after every publication.

## Evidence (read only, Node B, 2026-12-25)

- It is a regression of ours. `a48b79b4c` (the story sweep's fast predicate,
  2026-12-24) added the publication's kind and an `OFFSET 0` fence to the
  predicate the search shares. In the 158 story searches of the ten hours
  before corpusd restarted on it at 13:10:47Z none came back empty (mean about
  240 ms); of the 72 after it that were not cancelled by the caller, all did
  (mean about 3,550 ms). Its tests held the sweep's plan and not the search's,
  and nothing alarms on a search that answers "partial" with no rows.
- corpusd's journal, 00:30Z to 02:20Z: 40 `op=vector_search
  shape=vector_stories` lines, mean 3,139 ms; every line read had `rows=0` and
  about 3,580 ms, nine tenths of the 4 s deadline. Postgres logged the
  statement as cancelled by timeout up to 15 times in ten minutes.
- `EXPLAIN` of the statement: the planner expects 1 eligible passage of
  150,553; all but none are eligible. With custom and with generic plans it
  passed a 12 s limit. The same 40 passages, read by distance first and checked
  after, took 286 ms. A 30-day window read exactly also passed 12 s; checked
  after, 50 to 75 ms.
- The same journal: each full worker pass spent about 33 s in the story sweep
  and about 53 s from the start of the pass to the end of the story walk, 17
  passes or so in 110 minutes, to embed 1 to 16 new versions each. (The
  `embed_gap` line's `ms` is time since the pass began, embedding included, so
  its sum overstates the scans.)
- Reads that give the same answers: version edges without a vector, 1.9 s;
  the sweep's four sets, 5.6 s in all.
- On a small database the predicate raised on one malformed publication that
  was not the row's own: the plan asked every publication.

- From 02:36Z to 02:45Z passes ran back to back and about 25 captures were
  embedded while the rest waited. The paper's flush at 02:44:30Z asked for the
  neighbours of 51 captures: `unembedded=51`, joined 0, minted 47 events. The
  flush before it had 13 of 17 without a vector. Since the paper's restart at
  02:23Z, 44 of 802 captures joined an event. A capture with no neighbours is
  offered only the most recent events, so a second outlet's report becomes a
  rival event, and an event with one outlet cannot be published.

## Belief

The predicate was a filter of an ordered read. PostgreSQL estimates JSON
conditions badly, and with the publication's kind added it expected one row, so the ordered read looked as dear as the whole table and
lost to a plan that checks every passage before it sorts. The predicate now
sits in the select list over a limited subquery, where it can only be asked of
the rows the limit gave. The worker's scans asked per row what a set can
answer.

The captures' wait had the same source: the worker empties the list of just
written captures only between passes. A pass now serves that list between its
steps, and the neighbours answer names the captures that have no vector yet.

## Remaining error

- The paper's flush does not wait for a vector: it takes what is queued. That
  is a change to the paper (`unembedded_ids` is there for it), and the four
  embedder threads do about two captures a second, so a burst of 600 still
  takes five minutes.

- The full walk's note in
  `corpusd-three-repeated-full-scans-2026-12-24.md` said an incremental walk
  needs a change feed. It does not: the edges without a vector are one
  statement. That record is corrected.
- No alarm says that a search list has come back empty and partial for hours.
- The capture sweep, count and gap count still probe every capture each pass
  (2 to 5 s each).
- `embed_gap`'s `have` for stories now counts every version holding vectors, so
  between sweeps it includes withdrawn ones; `remaining` is exact.
- Under a burst a pass advances one story, or one batch of the backlog, between
  looks at the just-written captures, and a file in the spool inbox waits for
  the look to end.
- Whether searches that now see Choir's own stories change what writers do is
  not known.
