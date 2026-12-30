# K23-B2 Texture Source-Set Retirement Has No Structured Observability on `/api/runtime/observability`

Standing: governing | kind: happened | settled-by: live 06:00 UTC a485b0fd71 observability check (run_memory census complete, zero B2 lines in all 5 retained console logs) and code audit of f77d3753fb

## Problem

At `2026-12-30T06:00Z` on deployed `a485b0fd71`:

- `run_memory_retirement` on `GET /api/runtime/observability` reconciled all
  `43,032` run groups with zero older carry pins (`kept_carry_source_older_run_stays`).
- Across all `5` retained guest console files, there were **zero**
  `store: texture source set retirement:` log lines.

Because K23-B2 (`internal/store/texture_source_set_retire.go`) emits only
console log lines (`RetireTextureSourceSetsBacklog` line `2495`) and exposes no
structured census on `GET /api/runtime/observability`, an operator cannot tell
whether B2:

1. Never completed a drain since boot;
2. Completed immediately with `stopped=keys_not_validated`, `stopped=no_tape`,
   or `stopped=not_ready`;
3. Hit `doc_too_large` (`>50,000` surviving `choir.source_ref` rows per doc) or
   parity refusals (`ref_field_*`, `entity_field_*`, `barren`); or
4. Actively retired revisions whose log lines rotated out of the 5 retained
   console files.

## Evidence & Root Cause

On `f77d3753fb`:

- `internal/store/run_memory_census.go` records the last completed pass in
  memory and exposes `Store.RunMemoryRetirementCensus()` on
  `GET /api/runtime/observability` (`internal/agentcore/api.go:1224`).
- `internal/store/texture_source_set_retire.go` already computes `stopped`,
  `passes`, `ops`, `scanned`, `revisions` (`retired`), and fixed-vocabulary
  `spared` counts inside `RetireTextureSourceSetsBacklog`, logs them once on
  exit, and discards them without retaining an in-memory observability snapshot.

## Belief

Recording the bounded in-memory summary of the last completed/stopped B2 drain
inside `RetireTextureSourceSetsBacklog` (with zero extra SQL, zero retention
changes, closed fixed-vocabulary `stopped` and `spared` enums, explicit
absent-vs-zero distinction via `wakes` + optional `last_drain`, defensive copy
reads, and generation-guarded `Reopen` reset) and exposing it on
`GET /api/runtime/observability` closes the blind spot safely and reversibly.

## Remaining Error

- This observability-only change does not alter B2 eligibility, does not lift
  `doc_too_large`, does not delete `choir.source_entity` or shrink
  `choir.texture_revision`, and does not sum stored body bytes.
- Live Paper B2 status remains unknown until this observability change is
  reviewed, landed, deployed, and read on staging/Paper.

## Isolation on reopen

The first implementation also cleared the planner cursor and spared keys.
That could revisit previously skipped work after a reopen. The measurement
must reset only its own summary and generation. Check both cursor modes
and the outstanding spare list independently of the database lifecycle.
