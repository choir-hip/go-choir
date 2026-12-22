# The Paper VM's /health waits on the run lifecycle lock during tape commits (2026-12-22)

Standing: governing | kind: happened | settled-by: the Paper VM running the split-lock commit past minute 15 with scripts/check-live-paper-health exiting 0 and no /health deadline breach (claim 20261222T0810Z-p0-running-mu-split-and-bounded-statfs-keeps-paper-healthy)

Status: fix written with this record; not landed, not proved on staging.
Mutation class of the fix: orange; rollback: revert.

## Problem

`GET /health` on the Paper VM hangs with no bytes sent. The host's probe gives
up at 3 s, the R5 readiness guard trips, and the VM is rolled back.

## Evidence

Read live by the lead on 2026-12-22; the author of the fix did not re-read the
dump or the console log.

- On `bd1c196da`, `store_stalled` was cured (0 hits in 8 minutes), yet
  `/health` timed out (`context deadline exceeded`, over 3 s, 0 bytes) three
  times from 07:56:42Z to 07:58:33Z. R5 rolled the VM back to
  `8bc99ebd7491` (2026-12-07).
- A `/internal/debug/pprof/goroutine?debug=2` dump caught `HandleHealth`
  blocked for over 15 s in `Runtime.RunningCount()` at `rt.runningMu.Lock()`,
  on both the `503 store_stalled` path and the `200` path.
  `plannedRestartBusyWith` and `cacheReturnBusyColdRefusal` were blocked on the
  same lock.

## Root cause

`runningMu` did two jobs. It serialized run lifecycle transitions
(`persistActivationStateWithEvent`, `terminalizeRun`, the terminal check in
`ExecuteActivationSync`) across SQLite reads and writes, the projection tape and
the `CompareAndSwap` to corpusd. It also guarded the in-memory `running` map,
which `/health` counts. One slow commit therefore stopped every probe for as
long as the commit took.

A second, unobserved hazard was found by reading: `HandleHealth` called
`statfs` after `WriteHeader`, unbounded. Go buffers the answer until the handler
returns, so a stalled syscall would also hang the probe.

## Fix

- `runTransitionMu` (outer) serializes the slow transitions. `runningMu` (leaf)
  guards only the map and is never held across I/O or another mutex.
- Paths that sweep or read the map in order to end a run (the cancelled
  trajectory drain, the cancelled assignment sweep, the no-live-loop read) hold
  `runTransitionMu` across the leaf read. Without this, an activation between
  its terminal check and its registration would be missed: the old single lock
  covered that window.
- `Stop` never takes `runTransitionMu`: a transition blocked in a detached
  projection is released only by `Stop`'s own `InterruptDetachedWork`. It sets
  `stopping` and sweeps the map under `runningMu`; an activation admitted after
  that cancels itself and never registers.
- `statfs` runs as one shared flight with a 5 s cache, inside `/health`'s store
  budget. A probe without an answer omits `persistent_disk`.

## Remaining error

- Why corpusd `CompareAndSwap` or SQLite writes take over 3 s on this VM
  (search index warm and I/O pressure are suspected) is not measured. This fix
  only keeps the probe clear of them.
- The sweeps above still wait for a slow transition, as they did before.
- `RunningCount` can now read 0 while an activation is mid-admission; before,
  it waited, unless the activation had not yet taken the lock.
