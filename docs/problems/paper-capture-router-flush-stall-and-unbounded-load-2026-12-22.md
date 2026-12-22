# The live paper's event layer and Capture Router stopped routing while captures kept arriving (2026-12-22)

Standing: governing | kind: happened | settled-by: a deployed boot of the Paper VM logging `op=event_flush` and `capture router: pass` within 5 minutes of its first capture, and `scripts/check-live-paper-health` exiting 0 past minute 20

## Problem

The public paper stopped turning new captures into stories. Polls and intake
labelling ran; event resolution and routing did not. The health gate reported
`LIVE PAPER HEALTH: OK` because the newest story was still under 90 minutes old
(older `management_task` backlog updates refreshed it).

## Evidence

- Paper VM at `d0ae2c171aad`, booted 2026-12-22T17:01:30Z: `intake labels:
  flush` logged 373 times between 17:06Z and 18:04Z; `event layer:` and
  `capture router:` logged 0 lines.
- The previous boot (`bcca62ac9`, 16:17Z): the first `event layer:` output came
  at 16:56:42Z, then two `action=search_1source` lines 100 s apart (16:56:42Z,
  16:58:22Z), and the flush had not finished at the restart.
- The same boot, read again at 18:30Z (read-only, `console.log` on Node B):
  the first routing line is at 18:17:00Z, 70 minutes after the first intake
  poll; then six events were routed, 35 s to 174 s apart, the last at
  18:23:40Z; no `op=event_flush` line by 18:30Z. Boot phase
  `passivate_interrupted_activations` took 3 m 8 s.
- Arrivals on that boot (intake polls and new research reads, the two the log
  shows) left 20 gaps of 60 s or more before 18:17Z, the first at 17:06:52Z
  (135 s).
- A timer that resets on each arrival reproduces in a unit test on the
  unchanged code:
  `TestEventFlushStallSteadyArrivalsDoNotPostponeTheFlush` queues 30 captures
  30 ms apart with a 150 ms flush interval and sees no flush.

## Belief

Two faults are established from code; how much of this boot each explains is
not.

1. **The flush timer is reset by every arrival (reproduced).**
   `enqueueEventInputs` calls `scheduleEventFlushLocked`, which stops the
   pending timer and arms a new one for the full `eventFlushInterval` (60 s).
   `a8a9dd8f1` (2026-12-22) replaced `if q.timer == nil` with that call. Captures
   less than 60 s apart postpone the flush for as long as they keep coming, and
   nothing logs before a flush starts.
2. **It is probably not all of this boot.** The quiet gaps above should have
   let the timer fire near 17:08Z, unless arrivals the log does not show filled
   them. If so, that first flush ran for more than an hour.
3. **No phase of a flush had a bound or a log line (read from code).** The index
   load read up to 10000 events and 20000 memberships from a 106.6 GB
   `state.db` under the router guard with no deadline; the ready list had a 40 s
   bound, unmapped-peer reads only a per-call bound, the learning-fold cold load
   none. A flush that was stuck could not be told from one that never started.
4. **One flush routed every touched event serially (read from code).** Each
   single-source event may search. The search and its page reads were already
   bounded (`corroborationSearchDeadline`, 20 s), but the capture reads before
   it and the store commits around it were not inside that bound, and nothing
   ordered or limited searches per flush. A corroborated story waited behind
   every one of them while the router guard and `inFlight` were held. The 35 s
   to 174 s between routed events is mostly outside the search bound.
5. **The health gate had no view of routing (read from code).** It checked only
   the newest story's age.

## Fix

- The flush timer is armed once and left pending until it fires.
- Each load phase has its own deadline and the flush logs its start, the index
  load and its phase times.
- A flush routes non-search events first, then searches for at most
  `captureRouterSearchSlice` (45 s) of wall time, at least one search per pass.
  What is left stays in the in-memory retry queue and a follow-up pass runs
  5 s later. No search is capped or dropped.
- The health gate reports P0 when a boot has polled and has no completed flush
  and no router line.

## Later finding: recovery sweep held the router guard on an O(N) membership scan (2026-12-22)

- **Problem:** the background Capture Router recovery sweep held the owner's
  router guard while `store.EventMembershipOf` ran `ogListAllByMetadata`
  (`ListObjectsByMetadataPage`), an unindexed SQLite JSON scan of every
  `choir.event_membership` object's `$.capture_id` over the paper's 99.5 GiB
  `state.db` (7+ minutes for one capture). That starved the live
  `drainEventQueue` -> `resolveEvents` at `event_layer.go:460`, which waits on
  the same guard.
- **Evidence:** code reading (the sweep acquired `guard.TryLock` at
  `capture_router_recovery.go:476` and called `EventMembershipOf` inside it;
  `EventMembershipOf` called `ogListAllByMetadata`), plus a failure-first SQL
  query-spy test showing the old `json_extract` metadata scan.
- **Belief:** the scan is the dominant cost; every membership has been keyed
  `worldEventKey(computer, capture)` since `84344ffa8`, so a primary-key get
  serves all rows created by `PutEventMembership`.
- **Fix:** `EventMembershipOf` reads by canonical-ID primary key;
  `captureRouterRecoveryTickTimeout` (3 minutes) bounds every tick and
  releases the guard on timeout; the sweep logs each owner tick that read
  records or errored.
- **Remaining error:** live latency on the 99.5 GiB `state.db` and the
  deployed console line are not measured yet.

## Remaining error

- Why routed events are 35 s to 174 s apart, and where the first hour went, is
  not explained. Slow store reads and commits on the large `state.db` are the
  guess; this change does not make them faster. The new `index_load`,
  `capture router: search done ... dur=` and phase fields will say.
- The index load's 45 s bound has not been measured against the live
  `state.db`. If the smaller load still exceeds it, every flush fails at the
  load; the log will show it and the health gate will report P0.
- The learning-fold cold load reads the whole learning inbox, which only grows.
  It will pass its 30 s bound one day; it then fails closed and logs.
- The smaller index window (1500 events, 3000 memberships) means an older event
  is not in memory: a late second report can mint a second event, and a pending
  capture whose event fell out of the window is parked by the recovery sweep
  after three passes.
- A deferred search lives in memory only. A crash drops it, except where a
  pending-route record lets the recovery sweep find the capture again.
- The health gate asks for one completed flush or routing line per boot. It does
  not catch a flush that routes a few events and then hangs, as this boot did
  after 18:17Z, or a stall that begins after a healthy start.
