---
date: 2026-12-31
title: Ask Front to review stale pins when newer nominations are already available
class: red
---
What: The five-minute horizon pass checks the last applied Front report.
The editor must have answered the latest Beat round with an accepted
decision. Retired pins contribute no freshness. When every surviving
revision is over 90 minutes old and a newer active nomination is within
90 minutes and outside the edition's omissions, send one review Cast to the
same Front inbox. The editor reads the previous edition and pages through
the existing nominations. Only its normal validated report can publish.
Why: Front v7 was stale while newer stories existed. The public response
cannot show whether any of them had active nominations.
Proof: TestFrontRefresh initially observed two records instead of three.
The local worker then read both active references on the review record.
The test committed the editor's choice, preserved it across duplicate
passes, closed a later review on crash and accepted a new Beat wake.
Live recovery is not proved. The guest compares exact revision creation
times. Store B can publish later, so the public health check remains
independent. Archived pins previously aborted the sweep and an interrupted
nomination could trigger a review. Both failures reproduced locally.
Refresh errors are logged separately so other scheduled work keeps its
cadence. A negative lookup can still scan the complete Front inbox on
each pass. A newer real nomination permits a new review after an answer.
Replaced: Waiting exclusively for a Beat to send another nomination or
withdrawal. A review itself never adds evidence or schedules another review.
Undo: Revert this change. Existing review Casts are ordinary host records
with a previous edition reference and no nomination.

### Empty searches

Remember one empty search per owner and computer in the running process.
A change in assignment, answer, cursor, newest surviving timestamp or a
backward clock invalidates it. Retry at the first future candidate time.
A missing candidate stays out until another assignment or one of these
changes, including when an archived candidate alone becomes available
again without a new nomination. Recheck positive evidence and retry errors.
No cache entry authorizes a Cast. Restart discards all entries.

TestFrontRefreshEmptySearch counts scans, changes each input and exercises
the clock, a failed search and repeated positive searches. It passed under
the race detector with TestFrontRefresh and TestFrontNominations. The live
time saved has not been measured. Revert the cache to resume every scan.

### Sweep diagnostics

The five-minute pass now logs one fixed result per scope or no_scope when
owner enumeration yields nothing. A failure names its branch and Go error
type only. No owner, record, story or model output is logged. Only a successful result=cast line
means the review request committed, including an idempotent replay. A failed at= line identifies the check attempted, never its outcome. A successful request
does not establish that an editor answered or published. The unanswered
result means the last accepted decision and latest nomination are from
different rounds or conversations. It does not identify a crash.

The prior silent returns hid which precondition was absent during the
staging incident. Revert this diagnostic change to restore silent skips.
No new read, deadline or retry is introduced. Staging evidence is pending.
