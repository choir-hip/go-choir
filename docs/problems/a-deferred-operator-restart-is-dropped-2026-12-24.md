# A deferred operator restart is dropped or retried as something else (2026-12-24)

Standing: governing | kind: happened | settled-by: a test in which a deferred `restart_in_place` of a current computer is carried out by the sweep

## Problem

`operatorRestartInPlace` restarts a computer in place, onto the release it
already serves. When the guest defers it (a self-development apply, a live
capsule, a lifecycle operation in flight), vmctl keeps a pending entry and the
one-minute sweep is meant to ask again. It does not do what was asked:

1. The sweep forgets an entry whose computer serves the target commit. That is
   the usual case for this verb, so the restart is silently gone after a minute.
   An owner's update in the meantime drops it for the same reason
   (`ownerUpdate`).
2. When it does retry, it sends an ordinary deploy refresh, without the
   operator's `OwnerBusy` and `RestartInPlace`. A computer busy with runs, other
   than a critical or public platform one, refuses it until the entry's lifetime ends, and a wedged one never gets the restart
   without a marker.

## Evidence

Read from the code, by both review seats of the guest content change
(`internal/vmctl/deploy_refresh_retry.go`, `SweepDeployRefreshPending`). Present
on `origin/main` before that change. Not observed on a host.

## Belief

The pending entry does not record what was asked for. The entry's new `restart`
field is a start: the sweep would have to keep such an entry although the commit
is served, and pass both flags on. A retry without a marker is a crash boot, so
the fix needs its own review, and a bound on how late a restart may still come.

## Remaining error

Until then an operator whose restart answers "deferred" should check whether it
happened, and ask again if not.
