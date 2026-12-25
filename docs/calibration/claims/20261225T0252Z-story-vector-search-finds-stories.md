---
id: 20261225T0252Z-story-vector-search-finds-stories
recorded: 2026-12-25T02:52Z
who: claude
kind: runtime
p: 0.85
settle_by: 2026-12-26T12:00Z
evidence_source: corpusd's journal on Node B, "op=vector_search shape=vector_stories" lines after the deploy of the commit that adds this file
status: open
---
Story vector search answers inside its deadline. Baseline: 40 lines from 00:30Z
to 02:20Z had a mean of 3,139 ms, and every one read had `rows=0`. Test: over the
first 40 such lines that are not `err=context_canceled`, starting ten minutes
after corpusd restarts on that commit, at least 90% have `rows` above 0 and the
median is under 1,000 ms.
