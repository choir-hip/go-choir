# A refused management-task closure leaves no trace (2026-12-09)

## Problem

`closeManagementTask` commits a task's closing Report. When the store refuses
that commit (`store.ErrInboxRefused`), the function returned with no log line.
The task row stays `running`, because the row closes only inside the commit
(`closeTask`, internal/store/management_tasks.go:556), and nothing said why.

## Evidence

- internal/agentcore/management_tasks.go (before the fix, the commit's error
  branch): the log was written only when the error was not `ErrInboxRefused`.
- Found by the paper redesign's contract tests (scratchpad contract piece C6,
  DESIGN-FIX 9, and the ST10 path test): a closure command the planner refuses
  leaves the task row `running`, atomically, and the runtime logs nothing.
- The refusals a closing Report can meet: the round is not open or the record
  id is already committed (internal/store/inbox.go:298, :496), a closure of a
  task that does not exist (internal/store/management_tasks.go:492), or of a
  task already closed (:496). The last is the benign race the change keeps
  silent, after a re-read shows the row closed.
- The caller's own comment says "A round already closed ... is left as it is";
  that case is read before the commit (`current.State == Closed`), so it is not
  what the refusal branch handled.

## Belief

The swallow was written for the race where another path closes the round
between the read and the commit. That case is benign. The other refusals are
not, and shared its silence.

What happens to a refused task today: `managementTaskHoldsSlot` returns false
for a task whose run ended, so the slot frees, and it calls the closure again
on each slot-starter pass (internal/agentcore/management_tasks.go:377). A
persistent refusal is therefore refused on every pass and the row stays
`running`. No deadline sweep closes it: the deadline path
(`closeManagementTaskOfEndedRun`) ends in the same `closeManagementTask`.
The contract note says a deadline sweep closes it; the code has none.

## Remaining error

- This change makes the refusal visible; it does not close the row. A task
  whose closure the store keeps refusing stays `running` and logs once per
  starter pass until the refusal's cause is fixed. No occurrence on staging
  has been seen; the cause of a real refusal is not known.
- Closing a row without a Report would skip the round protocol and the
  capture residuals; that is a store change and is not made here.
