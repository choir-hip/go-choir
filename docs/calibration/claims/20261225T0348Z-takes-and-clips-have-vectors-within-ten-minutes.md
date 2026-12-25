---
id: 20261225T0348Z-takes-and-clips-have-vectors-within-ten-minutes
recorded: 2026-12-25T03:48Z
who: claude
kind: runtime
p: 0.8
settle_by: 2026-12-26T12:00Z
evidence_source: corpusd's journal on Node B (`op=vector_status` lines) and the count of new live takes and podcast clips written after the deploy that have a `vec_takes`/`vec_podcast_clips` row of the current model within ten minutes
status: open
---
A newly published take or podcast clip gets its vector through the named fast step,
without waiting for the five-minute idle interval or the podcast backfill. Test: for
the first 10 non-drill takes and 10 clips written after the deploy on staging, at
least 9 of each has a vector row of the current model within 10 minutes of its
`published_at`/`matched_at`.
