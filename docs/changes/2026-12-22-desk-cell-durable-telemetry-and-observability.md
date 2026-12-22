---
date: 2026-12-22
title: desk cell failure summaries are durable and served per desk
class: orange
---
What: a run that ran a desk cell now records one `desk.cell.summary` event when
it closes (desk, role, cell counts by class, retries, milliseconds, output,
prose and argument bytes), batched with the other run telemetry and never
retired. `GET /api/runtime/observability` gains `desk_cells`: the same counts
per desk since boot, with `runs_completed` and `runs_with_failures`. The console
`runtime: cell` lines are unchanged. A run that is passivated and reactivated
writes one summary for each activation that ran cells.
A research run's children share its run id: their cells are counted under their
own desk, and the run, its failure and its prose under the run's desk, which the
summary names.

Why: the `compile`, `timeout`, `poisoned` and `reduce_refused` classes were only
console lines, so they were lost on log rotation and neither desk learning nor
live telemetry could read them (Research spent 3,420 s over 215 runs with 23
compile errors).

Proof: not proved on staging. Tests written first and seen failing:
`TestDeskCellSummaryEventIsDurableBatchedTelemetry`,
`TestObservabilityServesDeskCells` and
`TestDeskCellTelemetryStatsAggregatePerDesk`, and
`TestDeskCellChildLoggingFirstDoesNotTakeTheRunsDesk`. Settle on staging by reading
`desk_cells` after a Paper sweep and a closed run's `desk.cell.summary` event.

Replaced: nothing; the console lines stay.

Undo: revert the commit. Recorded `desk.cell.summary` events stay readable as
ordinary events.
