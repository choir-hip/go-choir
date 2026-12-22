---
date: 2026-12-22
title: Continuous bounded SQLite incremental vacuum during retirement
class: orange
---
What: The telemetry-retirement wake now runs bounded `PRAGMA incremental_vacuum`
at the start of every ready wake (so pages freed by an interrupted previous
wake return immediately), after a `RetireTelemetry` error once it committed
ops, between `RetireRunMemoryBacklog` passes, inside `RetireRunMemory` after
every `runMemoryReclaimEveryOps` (25) committed ops with
`runMemoryInterimVacuumMaxPages` (65,536 pages, ~256 MiB) per call, and still
after telemetry partition GC. Reclaims stay in bounded 2,000-page chunks with
the existing 100 ms pause, skip a non-incremental file, and never start when
the context is already cancelled. The store records atomic
`incremental_vacuum_runs`, `incremental_vacuum_pages_returned` and
`last_incremental_vacuum_at` counters, served in
`/api/runtime/observability` under `telemetry_batching.incremental_vacuum`.

Why: [Paper disk growth and broken WM feedback loops](../problems/paper-disk-growth-and-broken-wm-feedback-loops-2026-12-22.md):
the live Paper VM was at 88.72% disk with `state.db` 99.46 GiB and already
`auto_vacuum=INCREMENTAL`; retirement had freed ~128,876 pages (~503 MiB)
internally, but the file stayed 106,795,728,896 bytes because
`StartTelemetryRetirement` ran `reclaimFreePages` only after the whole 32-pass
run-memory backlog returned (one pass takes hours at 118 ops/hour) and
`RetireTelemetry` errors skipped it. Deploy restarts interrupted the backlog
before any reclaim, pinning hundreds of MiB of freed pages.

Proof: failure-first tests in `internal/store/incremental_vacuum_test.go`
(V1-V7), run with `-race` against `auto_vacuum=INCREMENTAL` stores: an errored
`RetireTelemetry` after committed ops shrinks `state.db`; pre-existing
freelist pages are reclaimed at wake start while a stubbed backlog is blocked;
`RetireRunMemory` interim reclaim triggers every 2 ops and physically shrinks
the file; cancellation during an interim vacuum exits promptly; an
`auto_vacuum=0` store is a no-op with zero stats and the nil-store accessors
are safe; an open reader transaction keeps its snapshot during concurrent
`incremental_vacuum`; backlog passes reclaim between passes, partial errors
reclaim when the context is alive, and an already cancelled context skips
vacuum pacing. A probe confirmed concurrent `VACUUM INTO` (the compact copy)
and `incremental_vacuum` both complete under WAL, with writer latency bounded
by the chunk/pause; snapshot capture's `CheckpointAfterLongRead` (PASSIVE)
returns the truncated file once a long reader ends. Not proved on staging or
the live Paper VM.

Replaced: reclaim only as the last step of a fully completed retirement wake
(and skipped after a telemetry-retirement error).

Undo: revert the commit. The counters and wake-start/interim reclaim calls
disappear; no data or tape state is changed by the revert.
