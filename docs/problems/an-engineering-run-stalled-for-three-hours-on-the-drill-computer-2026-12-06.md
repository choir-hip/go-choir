# An engineering run stalled for three hours on the drill computer (2026-12-06)

Standing: governing | kind: exists | settled-by: the cause read from the computer's own records (the model call's outcome and the loop's state after the timed-out job), and a bound on how long a run may show running with no event

## Problem

On the drill account's computer an engineering run stayed in state
`running` for three hours and eight minutes with no event after its last
model call. While it lasted the computer counted as busy (one
self-development operation, one live capsule), so nothing could restart
it: it stayed on an old guest release through two deploys.

## Evidence

- Run `run:assignment-a79cfe09f7359d39346f8613`, created 22:38:59 UTC on
  2026-12-05: a rebase of the applied self-development change onto the
  new platform base. Its event list, read at 23:26 and again at 02:11,
  has 78 events both times.
- The last events: steady tool calls to 22:44:43; a park on capsule job
  `job-e7206e54706b` with a twenty-minute deadline; `capsule_job_park_ended`
  at 23:04:42 with state `timeout` after 1,198 seconds; one
  `loop.progress` with model token counts at 23:04:47; then nothing.
- Home's watcher logged "waits: the computer is busy" for it once per
  release, and the operator's refresh answered 409 busy until 02:13, when
  the refresh with the busy override paused the capsule and restarted the
  computer (one retry: the first call answered "live capsules are pausing
  for the restart").
- The run began ten minutes after a refresh in place and no move or
  restart touched the computer while it ran.

## Belief

Not known. The stall begins right after a capsule job timed out, on the
turn that follows it: either the model call that started at 23:04:47
never returned and nothing bounds it, or the loop ended without writing
a terminal event. The lead did not read the computer's own log before
restarting it, so the first is not told from the second.

## Remaining error

One run, on one computer, seen from the event list only. Whether the
restart closed the run as interrupted was not read.

## Why it matters

A computer with a stalled run is never idle, so it never takes a release
from the watcher and is never refreshed by a deploy: one stuck run pins a
computer to an old release until someone overrides it.
