# ResolveSubbeat repeatedly scans Paper headers while holding the router guard

Standing: undecided | kind: happened | settled-by: pending deployed Paper routing and health proof

## Problem and evidence

Paper VM `vm-1669020adcece51c2f5ff9b6df399ef5` on `1ad5a084eee6` stopped
making timely publishing progress. The supplied trace for 2027-01-01 UTC
reports seven consecutive five-minute timeouts in one pass.

```
03:48:08 capture router: research assign event=ev-e7a87e3d28822966b8d7: resolve subbeat: objectgraph sql: scan object: context deadline exceeded
03:53:07 agentcore: cache return ... reclaimed_mib=628
03:53:08 capture router: research assign event=ev-cd4eef59fc61e6487c04: resolve subbeat: objectgraph sql: scan object: context deadline exceeded
03:58:04 capture router: pass events=11 investigate=2 ... dur=37m30.47s
03:58:22 event layer: op=event_flush ... jev_ms=2169432
```

The Jev HTTP call took 435 ms at 03:22:02. The reported 36m09s includes
waiting to reacquire the same owner/computer guard.

## Cause and belief

A desk write, Front outcome or Beat forecast or outcome evicts the whole
routing index. A miss reads headers for both world-machine kinds in the
roughly 60 GiB state.db. The owner/computer/kind index still leaves hundreds
of thousands of JSON predicates to evaluate. A failed load leaves the next
event cold. Research assignment waits synchronously inside the guard shared
by live flushes and recovery. Cache pressure plausibly raised scan latency.
The reclaim line alone cannot attribute disk reads or establish causality.

## Failure list and remaining error

- A committed update, reclassification, tombstone or in-flight write can
  invalidate a usable index or make a warm answer differ from a cold one.
- An incomplete, stale or cross-scope derived read can silently misroute work.
  A trusted lookup that still walks the whole kind leaves cold starts exposed.
- Synchronous bootstrap or per-event fallback waits can serialize the queue
  even if every warm lookup is fast.

Test warm/cold equivalence under concurrent reads, mark trust and withdrawal,
sparse backfill, query plans and bounded waiting. First-pass duration, live
lock waits and publishing recovery require a deployed observation.
