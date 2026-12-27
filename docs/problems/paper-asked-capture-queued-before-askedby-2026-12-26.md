# Paper corroboration pages are queued before the worker attaches AskedBy (2026-12-26)

Standing: governing | kind: happened | settled-by: the deterministic
interleaving regression tests passing after the follow-up source fix and the
lane CI run on that commit.

Mutation class: orange for the planned runtime correction (capture routing and
event-layer routing; rollback revert); this checkpoint is yellow and changes no
runtime file.

## Problem

A corroboration search reads pages through `choir.Read` in
`dispatchCorroborationSearch`. `researchtools/read.go:263` calls
`Dependencies.OnCaptured` as soon as each new page is written. The production
hook in `internal/agentcore/tool_profiles.go:390` immediately queues the
capture for the event layer with `AskedBy` empty, then runs the world-machine
ingest. Only later, when the search completion passes its revalidation gate,
`internal/agentcore/capture_router_worker.go:780` queues the same capture again
with `AskedBy = job.eventID`.

If an event flush occurs between the read callback and that completion, the
first (unasked) copy resolves and gets a membership while the second copy is
discarded as a duplicate (`eventPendingLocked` skips captures with an existing
membership). The page has no vector yet and newer events can occupy the recent
slot, so the unasked copy often mints a rival event or joins the wrong one.
The same early callback also bypasses the completion's stale/settled gate: a
found page is already in the live event queue even when the completion later
refuses to ingest captures because the event generation changed or is terminal.
This is a structural race, not a claim that every missing corroboration in the
throughput audit was caused by it.

## Evidence

- Lead audit, window 2026-12-26 20:23Z to 2026-12-27 00:53Z (approx; rolling
  replay, no frozen logs): strict cohort of distinct events with a linked
  corroboration pick and enough fetched pages (`new_origins >= 2` for a lead
  search, `>= 1` for a corroborate search), excluding the final 600 s of the
  window: 538 completed search-done lines, 519 linked to a pick, 303 below the
  needed new origins, 5 censored near the window end, **211 distinct eligible
  events**, **106 with a follow-up (open/feed/attach_quiet/corroboration) and
  105 with none** through the window end. Success uses
  `t - net_ms/1000` as the lower bound, not a fixed 10-minute follow-up.
  Follow-up includes `attach_quiet`; the original cohort is unchanged by
  breaking `attach_quiet` out separately, and fixed-horizon metrics are kept
  separate.
- Offline aggregate-only replica in this lane:
  `scripts/audit-paper-asked-capture-order.py` preserves that method with an
  explicit window, censoring, attach_quiet breakdown and a separately labelled
  600 s fixed-horizon diagnostic; it emits counts only, never event/capture
  ids, text, URLs, private paths or secrets. Its synthetic selftest is first;
  the script never fetches anything.
- Code trace (static): `researchtools/read.go:240-263` writes the capture and
  invokes `OnCaptured`; `tool_profiles.go:389-392` calls
  `enqueueEventCaptures` (empty `AskedBy`) and `ingestCapturesWorldMachine`;
  `dispatchCorroborationSearch` in `capture_router.go:2150-2242` invokes that
  read via `HostEgress`; the completion revalidates at
  `capture_router_worker.go:772-785` and only then calls
  `enqueueEventCapturesFor(..., job.eventID, ...)`. `eventPendingLocked` /
  `event_layer.go:1215-1235` drops a later input once the capture already has
  a membership; `mergeEventInput` only preserves `AskedBy` when both copies
  share one flush batch.

## Other producers and dedup

- The synchronous `performCorroborationSearch` path (`capture_router.go:2047`)
  also calls `enqueueEventCapturesFor` after the same `HostEgress` read, so it
  has the same early callback ordering.
- `poll_source` (`researchtools/poll_source.go:120`) and the scheduled source
  poll (`agentcore/source_schedule.go:296`) do not carry an asked event; they
  are not the source of the lost `AskedBy`.
- Store B's ready list (`agentcore/capture_router.go:2257` `readyCaptureInputs`)
  reconstructs captures without `AskedBy`. If a search page resolves via the
  early callback or the ready list before the completion's asked copy, the
  membership wins and the asked copy is dropped; if the completion rejects a
  stale/settled capture, the ready list can still offer that capture later.
  The follow-up source fix must review this producer alongside the early
  callback, not patch only one call site.
- `eventPendingLocked` / `mergeEventInput` already preserve `AskedBy` when the
  two copies are in the same batch (covered by
  `TestAFoundPageIsOfferedTheEventThatAskedForIt`); the regression is the
  interleaved first flush and the stale/settled bypass.

## Belief and objective forecast

The diagnosis is confirmed by static code reading; the base checkpoint is
expected to turn the new deterministic tests red in lane CI without touching
runtime code:

1. ordinary research `choir.Read` still queues its capture (Research true,
   no `AskedBy`) and world-machine ingest still happens;
2. a first flush between the search page callback and the worker completion
   must not strand the page on a rival event: with the asked event outside the
   recent slot, the found pages join the event that asked;
3. when the asked event generation becomes terminal before completion, the
   found page must not enter the event layer at all;
4. world-machine ingest from the early callback must be preserved while only
   the asked event-layer routing is deferred.

## Planned source fix (not in this checkpoint)

Only after the red baseline is observed: separate the shared early callback
so the world-machine ingest still runs for search reads, while the event-layer
queue for a corroboration search read is deferred to the existing completion
(and synchronous search) path that attaches `AskedBy` after the stale/settled
generation gate. Also make the ready-list/other producer path unable to
resurrect a rejected or unasked search page; keep all existing thresholds and
no extra Jev calls. Add minimal aggregate-only observability for asked pages:
offered count, landed count, score bucket and tentative count, with no text,
URLs, capture/event ids or private data. This runtime change is orange
(`rollback: revert`), touches guest security surface files under
`internal/agentcore/` / `internal/researchtools/`, and will need the normal
independent non-author review and `Security-Effect` trailers when it lands.

## Remaining error

- The live rolling replay can differ from the lead aggregate counts; no frozen
  logs exist, and this lane does not fetch live data.
- This checkpoint deliberately has no runtime fix, no local Go build/test and
  no staging writes; the base tests are expected to fail and are routed to lane
  CI.
- Whether other producers (especially the Store B ready list) also drop
  `AskedBy` in live traffic is not measured yet; the problem and planned fix
  name it explicitly for the follow-up.
