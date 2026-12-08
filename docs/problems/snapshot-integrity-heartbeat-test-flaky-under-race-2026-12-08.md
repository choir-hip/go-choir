# The snapshot integrity-check heartbeat test fails under the race detector (2026-12-08)

Standing: governing | kind: happened | settled-by: the cause read from code, a fix, and the test passing in 20 race runs on CI

## Problem

The test `TestTheIntegrityCheckHasItsOwnDeadlineAndBeatsOnlyWhileItRuns` in
`internal/snapshot/snapshot_restore_deadline_test.go` failed with "a
heartbeat was reported after the check ended". It failed in CI run
48024674608 (Go Test, race, non-runtime shard 6, 2026-12-08 09:09Z), on a
lane, R1, that does not touch `internal/snapshot`. Main's recent CI runs
were docs-only and did not run it.

## Evidence

The test makes the check hang until its 200 ms deadline, with a 10 ms
heartbeat. It records the time the check returned and the time of the last
heartbeat, and requires the heartbeat to come first. The CI log shows the
restore verifying 4235264 of 4235264 bytes, then the failure at 0.94 s.

## Belief

Not settled:

- Either the restore's heartbeat goroutine can send one more beat after the
  check has returned, which would be a real defect against "beats only
  while it runs";
- or the test compares two clocks that are read without ordering.

The code decides which. Until it is fixed, any lane whose CI runs this
shard may fail on it.

## Remaining error

One failure has been seen; the rate is unknown.
