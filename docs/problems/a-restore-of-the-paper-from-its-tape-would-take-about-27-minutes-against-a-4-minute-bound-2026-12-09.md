# A restore of the paper from its tape would take about 27 minutes against a 4-minute bound (2026-12-09)

Standing: governing | kind: happened | settled-by: the paper has a snapshot whose replay tail is under the bound, or a record says why the bound is not met and what the restore costs instead

## Problem

After the planned refresh at 05:28Z, the paper's journal logged
`runtime: snapshot floor-limited`, with an estimate that replaying
182,583 events would take 26 minutes 56 seconds against a bound of
4 minutes. The durable-hosts claim
([definition](../definitions/choir-durable-hosts-2026-12-08.md)) is that
a computer is restored on the other server within its bound. For the
paper that claim does not hold today.

## Evidence (read-only, 2026-12-09, measured on home)

- `internal/agentcore/snapshot_producer.go:988` logs the line.
  `snapshotReplayBound` is `4 * time.Minute` (line 115). The estimate is
  the tail divided by the rate. With no measured rate the code uses
  `snapshotAssumedReplayRate`, 113 events/s (line 122). 182,583 / 113 =
  1,616 s = 26 m 56 s, which is the quoted figure, so the estimate used
  the assumed rate and not a measured one.
- The capture-cost floor (around line 432, `snapshotCaptureFloor`) blocks
  the next replay-time capture until enough time has passed since the
  last, longer when the last capture was expensive.

## Belief

A newer snapshot would shrink the tail and bring the estimate under the
bound, but the floor refuses to take one because the last capture was
expensive. The 27 minutes is an estimate from an assumed rate, not a
measured restore. Both facts together mean the bound is not met and the
producer cannot repair it on its own while the floor holds.

## Remaining error

- How the capture cost (duration and bytes) is computed and why the
  paper's last capture counted as expensive.
- The real replay rate for the paper. If it is well above 113 events/s
  the true time may be under the bound.
- No restore of the paper from its tape has been run, so the real time is
  unmeasured.
