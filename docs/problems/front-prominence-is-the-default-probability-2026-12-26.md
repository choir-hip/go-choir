# The front's prominence is nearly constant, so it does not rank

Status: open. Record only; no runtime change. First written 2026-12-27T01:05Z,
before the cause was settled and before the new measurement below.

## Initial observation (unexplained)

Lead, `GET https://choir.news/api/platform/publications/front?limit=100`, no
cursor, raw `stories` array, literal `prominence` field: 98 of 100 rows are
exactly 0.5, one is 0.475, one has no field. In the first 30 rows all 30 have
the field and 29 are 0.5.

## Evidence so far

- Earlier readings are of different things and must not be compared as one
  series. `docs/changes/2026-12-22-wm-prominence-front-loop-and-newsroom-sweep-fix.md`
  and its claim set coverage (presence) as the goal; the campaign's K9 note of
  Dec 22 says 12 of the top 30 were at 0.5; `docs/current-architecture.md`
  (Dec 25) says only that 29 of 30 carry the field.
- Staging served commit `8f683c6b1f` (response header `x-choir-build-commit`,
  `/health`). The source read for this record is `e3ad8eaa15`. Guest runtimes
  emit the score; their build was not read.

## Hypothesis (static reading, not yet confirmed)

A write that declares no `prominence_horizons` is given 0.5 at 1 h, 24 h, 7 d
and 30 d (`wmBuildProminenceItems`). The score is read at publication, moments
later, when no later source can have arrived, so it is the weighted mean of the
emitted probabilities: 0.5. A republished story with a settled 0.5 forecast is
damped by `1 - 0.2 * 0.25 = 0.95`, giving 0.475.

## Belief and remaining error

Belief: probably right. Not established: whether agents never declare horizons,
or declare 0.5; whether the live guests run this source; how much of the order
a reader sees would change if the field were informative; whether any
alternative predictor is better.
