# A deferred operator restart is dropped or retried as something else (2026-12-24)

Standing: governing | kind: happened | settled-by: `TestRestartInPlaceKeepsTheGuestCorrectnessRefusals` and `TestADeferredRestartLeavesADeploysPendingUpdateAlone`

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

## Fix (2026-12-24)

A deferred operator restart is no longer queued. It happens when it is asked
for, or the answer is `deferred` with the reason and the operator asks again.
Carrying the request in the queue was the other choice; it would restart a
computer up to a day later at a time nobody chose, and a retry of a wedged
guest without a marker is a crash boot, so it would need a limit of its own. A
deploy's own pending update of the same computer is left as it was. The queue's
`restart` field, added the same day, is gone.

## Remaining error

None known. Not yet exercised on a host.
