---
date: 2026-12-24
title: the actor dispatcher waits after a failed store call
class: orange
---
What: When a store call in an activation fails (epoch, snapshot, backlog,
record attempt, defer, commit), the dispatcher now holds that mailbox before
trying again: 250 ms doubling to 10 s, jittered down to half, counted per
mailbox in memory and reset by a success. Other mailboxes and shutdown are not
delayed, and no wake is acknowledged. A failed epoch, snapshot or backlog read
spends no delivery attempt; a failed "record attempt" can, if its read fails
after its update. An epoch conflict and an ended context are not held. One log
line per hold.

Why: the dispatch after a failed activation was immediate, so a store that
refused writes kept a computer at about 1.2 cores
([record](../problems/actor-dispatcher-spins-on-a-failed-store-write-2026-12-24.md)).

Proof: not proved on any computer. Local tests with `-race` in `internal/actor`
and `internal/actorruntime`; the new behaviour tests fail on the old code. The
live measure is claim `20261224T0700Z-no-guest-spins-on-store-failures`.

Limits: a lasting failure is retried every 5 to 10 s per owed mailbox. A commit
that fails after the handler ran still runs the handler again after the wait,
repeating its model calls, and that delivery still counts toward the 8 after
which the update is given up.

Replaced: the immediate retry on a store error.

Undo: `git revert`. Nothing durable changes.
