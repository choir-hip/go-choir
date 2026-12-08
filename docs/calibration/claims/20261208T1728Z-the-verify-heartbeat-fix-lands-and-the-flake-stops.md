---
id: 20261208T1728Z-the-verify-heartbeat-fix-lands-and-the-flake-stops
recorded: 2026-12-08T17:28Z
who: lead
kind: landing
p: 0.6
settle_by: 2026-12-09T18:00Z
evidence_source: the lane CI run of lane/snapshot-beat-race on its rebased HEAD; the lander's log (land8.sh, one attempt); main's CI run (matched by head SHA in the unfiltered run list) and the staging deploy; then the next ten CI runs on GitHub that run the non-runtime shard holding internal/snapshot
status: open
---

The verify heartbeat ordering fix (lane `snapshot-beat-race`) has a green
lane run, lands on one lander attempt, deploys green, and in the next ten
CI runs that run internal/snapshot's race shard,
TestTheIntegrityCheckHasItsOwnDeadlineAndBeatsOnlyWhileItRuns does not fail.

False if the lane run is not green, the lander sets the lane aside, the
deploy is not green, or the test fails in any of those ten runs.
