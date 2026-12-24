# The front desk's forecast is rewritten whole for each new topic, and holds the Paper's writer (2026-12-24)

Status: open; cause read live, no fix built. Mutation class of a fix: red
(learning records).

## Problem

While this forecast is written, every other write on the Paper waits, for 17 to
35 seconds in the cases seen. The source-row clean-up showed it first: its
slowest operations were waiting for the lock, not working.

## Evidence

Read only, the Paper on `14985165c`:

- Of 37 clean-up passes between 12:30Z and 14:23Z, 9 had an operation of 16.8 s
  or more. Size does not explain them: three such passes removed at most 291 to
  481 rows in any operation, and larger ones ended in 1 to 3 s.
- Goroutine samples every 4 s from 14:25Z to 14:37Z caught two cases. At
  14:30:26Z to 14:30:42Z the clean-up waited in `AppendNewPrivatePayload` for the
  appender's mutex. The holder was `ensureNewsroomGroundForecasts` →
  `RecordParentGroundForecast`, inserting graph edges and reading index pages
  from disk, first in `DryRunProjectionBatchAt` (three samples), then again in
  `finalizeBatch`. At 14:36:50Z the same writer was in its dry run for three
  samples and then in the real write.
- Both followed an `emergent beat sweep` line by 4 to 6 seconds. The sweep runs
  about every 6 minutes and promoted something each time in the log read.

By code (`internal/agentcore/wm_newsroom.go`): `newsroomGroundForecastDesks`
gives the front desk the union of the topical entities of every beat that is not
dormant, and `newsroomGroundPriorActive` accepts an open forecast only if its
entities equal that union exactly. One new topic therefore writes a new forecast
with an edge for every entity. The older ones stay open until their horizon.

## Belief

The cost is edges times cold index pages, paid twice. The number of entities was
not read, nor whether every sweep's promotion adds a topic.

## Remaining error

Not fixed. Candidate: record a forecast for only the entities that no open
forecast of that desk covers, which keeps the coverage and makes the write as
large as the change. It changes how many forecasts settle and with which
entities, so the learning-record owner decides. A separate, general cost stays:
a batch is applied once to be rolled back and once for real, both under the lock.
