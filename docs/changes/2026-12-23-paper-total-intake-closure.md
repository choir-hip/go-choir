---
date: 2026-12-23
title: total intake closure: no new or queued intake task takes a slot, and the sweep closes them all in batches
class: red
---
What: `choir.Delegate` refuses intake, and the management prompt and the verb's
summary say so. The slot starter drops queued intake tasks before it fills a
slot and refuses one handed to it directly, so none is claimed or run.
`SupersedeLegacyIntakeTasks` (`POST /api/worldmachine/supersede-intake`) now
closes delegated intake tasks as well as host-minted ones, 50 closing Reports to
a commit, one at a time when a batch is refused. It answers `queued`, `closed`,
`skipped`, `remaining`, `requeued_captures` and `requeue_failed` (`superseded`
is renamed `closed`). Undisposed captures of the closed tasks whose captures
record is under 24 hours old, with no event and no settled route, are read,
label-checked and queued for the Capture Desk router. Management's cell reads
pass over superseded closing Reports.

Why: the live paper on 2026-12-23 held 1,535 queued intake tasks (498
host-minted, 1,037 delegated, about 22 hours old) in all 8 management slots,
about 43% of desk runtime (the lead's trace read). The sweep skipped the
delegated ones and closed one task per commit, about 13 s each.

Proof: `internal/agentcore/supersede_total_intake_test.go`, run with `-race` in
the lane. Not proved on staging: it needs a deploy, one call of the endpoint on
the paper and a read of its counts, the queue line and
`scripts/check-live-paper-health`. The batch's speed on the live store is not
measured.

Conjecture delta: retired intake work was still holding the paper's management
slots; refusing it at the two entrances and draining the rows frees them.
Untested on the live paper.

Protected surfaces: inbox commits and task closures on the tape; the management
task lifecycle; what management's cell reads from its inbox; capture labels on
the requeue path (the recovery sweep's check, fail closed).

Evidence class: local tests only.

Heresy delta: repairs a retired path that still ran and could still be opened.
Leaves the management task machinery and the `choir.Delegate` verb in place
with no kind they can open. No new switch: the two new runtime fields are set by
tests only.

Residuals: running intake tasks are not swept; they end by their deadline or a
planned restart. The requeue is memory only, so a restart before the flush drops
it (the captures stay undisposed and on the tape). The closing Reports stay in
management's inbox; the first read after a sweep loads and passes over all of
them until management's cursor moves past.

Replaced: the sweep that closed only host-minted tasks one commit at a time.

Undo: revert the commit. Rows already superseded stay closed; their captures
are unfated.
