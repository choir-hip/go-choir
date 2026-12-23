---
date: 2026-12-23
title: K9 WM11: delete the retired legacy intake routers and stop source polls waiting on them
class: orange
---
What: Source polls no longer call the intake labeller. Deleted `intake_labels.go`,
`intake_job.go`, `intake_shadow.go`, `intake_overrides.go`, `arrival_task.go`,
`management_opening_page.go`, `management_candidates.go` and `cmd/intake-shadow`.
The recorded Jev call path moved to `jev_call.go`, the text helpers the Capture
Router and event layer use to `capture_text.go`. A delegated management task is
now handed its records only and reads stories with `choir.Stories`; no candidate
stories or judgment answers are asked for. A management `texture:new` Cast still
needs a `main_point` and may not name `succeeds`. A poll that captures something
logs `source schedule: <id>: poll captured=<n>`, which
`scripts/check-live-paper-health` now counts for its stalled-router check.

Why: after WM10 cut arrivals over to the Capture Router, each poll still waited
on the retired label flush. On the paper on 2026-12-23 (01:29 to 03:42 UTC, as
reported by the lead from live traces) that flush timed out 71 times on SQLite
and 460 source agents were due and not running.

Proof: build, the `agentcore` tests and the repo gates in the lane. Not proved on
staging: the backlog draining and the timeouts stopping need a deploy and a read
of the paper's console.

Replaced: the per-poll Jev labels, the host-minted intake task per arrival, the
task opening's story page and candidate offers, label corrections, and the
labelling shadow comparison tool. Kept: all store and tape decoding of
`management_task`, `capture_label`, `capture_label_override` and `routed_to`
records; `SupersedeLegacyIntakeTasks` and `POST
/api/worldmachine/supersede-intake`; `choir.Delegate`, task runs and closure;
`choir.Feed`, `choir.Decline`, `choir.Stories` and the `intake.labels` setting
that gates them.

Undo: revert the commit.
