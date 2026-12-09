---
date: 2026-12-09
title: a refused management-task closure is logged
class: orange
---
What: `closeManagementTask` logs a closing Report the store refuses (`store.ErrInboxRefused`): `runtime: management task <id> closing Report refused (<reason>): <store text>; the task stays running`. A refusal because another path closed the task first (the row is read again after the refusal) stays silent. The task row is not changed by a refusal, holds no slot (`managementTaskHoldsSlot`), and the next slot-starter pass is the only retry; no loop was added.
Why: the paper redesign's contract tests found the refusal dropped with no log, so a task stayed `running` with no trace. Problem record: docs/problems/refused-task-closure-is-silent-2026-12-09.md.
Proof: not proved. Test `TestRefusedTaskClosureIsLoggedAndLeavesTheTaskRetryable` (internal/agentcore) drives a refused closure and asserts the line and the end state. No deployed proof has run.
Replaced: the silent return on `ErrInboxRefused`.
Undo: revert the commit.
