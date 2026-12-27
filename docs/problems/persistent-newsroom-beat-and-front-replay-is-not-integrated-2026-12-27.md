# Persistent beat and front desks have primitives but no integrated offline replay (2026-12-27)

Status: open; recorded before adding `internal/newsroom`. Evidence is the
working tree at `4cbea8b392`; no live Paper data, provider call or production
write was used.

## Problem

K27 asks for persistent beat desks and a distinct persistent front editor over
the existing world-machine and editorial primitives
([definition](../definitions/choir-persistent-newsroom-2026-12-27.md)). The
pieces exist separately:

- `internal/worldmachine` has capture/event/forecast/lesson/citation/settlement
  storage, the newsroom tree and `ResolveBeatForSnapshot`, `MatchSource`
  subscription matching, prominence forecasts, and calibration/trust views.
- `internal/editorial` replays real production projection batches into a
  fixed-head/fixed-clock witness ranked by `frontrank.RankScored`.
- `internal/types` has the commitment precommitment/report records; research
  already casts and reports through them in the live system.

What is missing is one offline, deterministic, rerunnable path that joins
those pieces for Sports and Geography beats and a distinct front editor. The
following failure list is what a reader cannot currently prove from code:

1. No offline producer drives `worldmachine` capture arrivals through
   `ResolveBeatForSnapshot` and attaches them to persistent incident outcome
   events, so Sports/Geography routing and separate-event controls cannot be
   compared on one recorded stream.
2. No beat trajectory records incident links, beliefs, disputed facts, open
   questions, prior decisions and active lessons across captures, and no path
   rebuilds it after a restart or full replay from the sealed input.
3. Beat predictions cannot be exercised as subscriptions end to end: forecast
   event creation, `MatchSource` matches, mechanical settlement (including
   lapsed/negative outcomes that late evidence must not flip), and desk
   calibration are not shown together on one stream.
4. There is no batched material-wake ledger showing that several deliveries in
   one batch coalesce to one wake per affected desk while duplicates, repeated
   sources, clock ticks and unchanged nominations produce no wake.
5. Equivalent research questions from two desks are not coalesced into one
   run with one attributed result, and reuse of a sufficient answer or the
   reason a new investigation is worth its cost is not recorded.
6. A revision of the same account and a sibling story are not distinguished
   with inspectable citation additions/removals, removed-citation reasons,
   manifest anchors, world-machine `wm_cites` lineage, or a recorded reason a
   sibling is distinct.
7. The front editor has no separate trajectory over cross-beat nominations,
   reconciliation of overlapping nominations once, challenges/commissions, lead
   and placement choices, consequential-omission forecasts, lessons, and
   ranked reproducible editions built from the real editorial witness.
8. Per-outcome cost receipts do not exist for the offline path, and no receipt
   states honestly which costs are unknown when no provider call or usage
   ledger exists.

## Evidence

- `internal/worldmachine/newsroom.go`, `beatgraph.go`, `prominence.go` and
  `capture.go` expose the instructions; `internal/agentcore/wm_newsroom.go`
  and `wm_beat_rlm.go` are live-runtime wiring, not an offline replay.
- `internal/editorial/editorial.go` and `replay.go` accept production
  projection batches and return witnesses, but `internal/platform/editorial_replay_integration_test.go`
  builds them through a disposable PostgreSQL fixture; no service-free
  world-machine/editorial producer exists for a recorded beat/front stream.
- `docs/definitions/choir-persistent-newsroom-2026-12-27.md` starting evidence
  names the Sports/Geography, watch guide, revision/citation and front sections;
  its N1/N2 stations remain pending and this slice does not claim either
  station complete or any quality improvement.

## Belief

An additive package `internal/newsroom` with a sealed scenario input can drive
the existing `worldmachine` and `editorial` primitives deterministically, emit
a receipt with trajectories, subscription matches, coalesced research,
revision/sibling lineage, front nominations and ranked editions, and prove all
of the above with local Go tests and no network, provider or live write.

## Remaining error

- This slice uses a deterministic offline desk policy (no model calls) and a
  fixture research provider; it cannot show that a live RLM policy makes better
  editorial choices or that total inference tokens fall on a held-out stream.
- It does not wire production boot, live capture routing, provider calls,
  staging deployment, or the K23 storage migration. Those remain separate
  integration and review boundaries.
