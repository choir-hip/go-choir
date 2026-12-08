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

A real defect, in the code (`verifyWithHeartbeat`, `internal/snapshot/snapshot.go`):
the ticker goroutine's `select` chose at random between a tick and the end of
the check (`done` or the check's deadline context), so when both were ready it
could report one more `verify-beat` after the deadline had passed and the
check had begun to return. The join (`<-beats`) kept it from outliving the
function, but not from beating after the check's end. Reproduced locally:
45 failures in 300 runs under -race. A re-check after the tick narrowed it
but left a window (check then act; the context ends asynchronously). Fixed
as an ordering: the check's end sets a flag under a mutex before it cancels
the check's context, and a beat is reported with that mutex held, so every
beat completes before the check can see its end. Not yet seen on CI.

## Remaining error

Two CI failures were seen; locally 15% before the fix. A Progress callback that blocked would delay the deadline's cancel by its own time.
