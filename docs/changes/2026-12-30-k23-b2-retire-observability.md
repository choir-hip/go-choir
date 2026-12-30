---
date: 2026-12-30
title: In-memory last completed K23-B2 Texture source-set retirement drain census on observability
class: orange
---
Standing: built | kind: happened | settled-by: local -race tests in internal/store and internal/agentcore plus repo gates on branch off f77d3753fb; lane CI and live observability proof still required

What: Added a bounded, strictly read-only in-memory census of the last
completed/stopped K23-B2 Texture source-set retirement drain in
`internal/store/texture_source_set_census.go` and exposed it as
`texture_source_set_retirement` on `GET /api/runtime/observability`
(`internal/agentcore/api.go`):

- `RetireTextureSourceSetsBacklog` (`internal/store/texture_source_set_retire.go`)
  records `StartedAt`, `FinishedAt` (UTC), closed-enum `Stopped`, `Passes`,
  `Ops`, `Scanned`, `Retired`, and bounded closed-vocabulary `Spared` counts
  (capped at `64` entries with unknown reasons folded into `"other"`, unknown
  stop strings coerced to `"error"`, zero raw errors, IDs, or SQL) in its
  existing exit `defer`, executing **zero extra SQL** and changing **zero**
  retention rules.
- `Store.TextureSourceSetRetireCensus()` returns a defensive copy (never touching
  SQLite; safe on a closed store; `nil` only on a nil `*Store`). Before any
  drain completes (or after `Reopen`), `Wakes` is `0` and `LastDrain` is `nil`
  (omitted in JSON), cleanly distinguishing "no completed drain yet" from a
  completed drain that retired `0` revisions (`Wakes >= 1`, `LastDrain` present).
- `Store.Reopen` (`internal/store/open.go`) resets only the
  census while bumping an internal generation counter so any stale pre-Reopen
  drain completion cannot overwrite the adopted store's fresh census.

Why: At `2026-12-30T06:00Z` on `a485b0fd71`, `run_memory_retirement` reconciled
all `43,032` groups with zero older carry pins, while all 5 retained console
logs contained zero Texture source-set retirement lines, leaving operators
blind to whether B2 never ran, stopped on `keys_not_validated`/`not_ready`, hit
`doc_too_large`, or hit parity refusals
([problem record](../problems/b2-texture-source-set-retire-observability-gap-2026-12-30.md)).

Proof: The first reset cleared both planner cursor modes and the spare
list. The isolation test reproduced those changes before the correction.
Uncached local race tests for the census and four retirement controls
passed (5.637s), as did the agentcore HTTP test (2.372s) and go vet for
both packages. The overflow test supplies more than 64 distinct allowed
reasons and checks count conservation with and without a prior other bucket.
Claim 20261230T0605Z-k23-b2-retire-observability remains open.

Limit: A simulated stale completion checks only the summary generation.
The census does not quiesce a running drain. A zero wake count cannot
distinguish a drain still in progress from one that never started.
These counts measure neither eligible bytes nor file shrinkage.

Replaced: Operators previously depended on the retained console logs alone.
Existing logs remain available.

Undo: Revert the census commit. No schema, tape or retention changes.
