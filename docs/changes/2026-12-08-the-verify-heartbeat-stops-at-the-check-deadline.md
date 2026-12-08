---
date: 2026-12-08
title: the verify heartbeat stops at the check's deadline
class: orange
---
What: `verifyWithHeartbeat` (`internal/snapshot/snapshot.go`) re-checks, after a tick and before it reports, that the check has not returned and its deadline has not passed. A tick and the end of the check could be ready together and `select` picks one at random, so the heartbeat goroutine reported one more `verify-beat` after the check's deadline, against the function's own comment ("until the check returns or that deadline passes") and "beats only while it runs".
Why: `TestTheIntegrityCheckHasItsOwnDeadlineAndBeatsOnlyWhileItRuns` failed in CI under -race on lanes that do not touch the package (runs 48024674608, 48032535354); `problems/snapshot-integrity-heartbeat-test-flaky-under-race-2026-12-08.md`.
Proof: the test, `-race -count=300` on the Mac: 45 failures before, 0 after. The whole `internal/snapshot` package under -race: ok. Not proved on CI.
Replaced: nothing. The beat is still deadline-bounded, not tied to progress.
Undo: revert the commit.
