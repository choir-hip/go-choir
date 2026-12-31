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
