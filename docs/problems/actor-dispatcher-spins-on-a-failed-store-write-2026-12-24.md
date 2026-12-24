# The actor dispatcher spins while the store refuses a write (2026-12-24)

Status: fixed in lane `dispatcher-store-backoff`; not landed or deployed.
Mutation class: orange.

## Problem

A store error inside an activation ended the activation with no wait
(`internal/actor/dispatcher.go`: epoch, snapshot, backlog, record attempt,
defer, commit). The activation's deferred `Notify` then dispatched the same
mailbox again at once. The retry backoff (`holdAfterFailure`) covered handler
errors only. A failed commit ran the handler again each time, which can repeat
model calls.

## Evidence

From a read-only investigation on 2026-12-24, not re-read from the host by the
author of the fix: on Node A, d@e (`vm-70070…`) ran at about 1.2 cores. The
host disk filled at 2026-12-23T18:49:34Z; the computer's data disk has been
unwritable since (SQLite 778 `IOERR_WRITE`, 1034 `IOERR_FSYNC`, then 8,
read-only) and it still has due wakes. `candidate-fleet-e15…` and
`candidate-fleet-bf04…` are unwritable since 18:51 and do not spin. The Paper
would spin the same way after a lasting write failure.

In a test on the old code, one failing store call with one owed wake was
repeated 5,000 to 18,000 times in one second
(`internal/actor/dispatcher_store_backoff_test.go`).

## Fix

Every store error in `activate` other than an epoch conflict or an ended
context holds that mailbox on the handler retry's steps: 250 ms doubling to
10 s, jittered to between half and all of the step. The count of failures in a
row is kept in memory, reset by an activation whose store calls succeed, and
dropped for a mailbox with nothing due (one holding only deferred work starts
again at the first step). Nothing is written and no wake is
acknowledged. One log line per hold.

## What still repeats

- A lasting failure is still retried, once every 5 to 10 s for each mailbox
  that is owed, for as long as it lasts. There is no total limit.
- A commit that fails after the handler ran runs the handler again after the
  wait, with its model calls and any effect it made outside the emission
  buffer. The delivery attempt was recorded before the handler, so with a
  store that records attempts and refuses commits an update is given up after
  8 deliveries, as before, now spread over at least 12 s. An update with no
  give-up route (no error sink, or itself a `delivery_failed`) reruns for as
  long as the commit fails.
- A failed defer write leaves its delivery attempt counted, so it can reach
  the same limit. The dispatcher cannot take an attempt back from a store that
  refuses writes.
- A restart forgets the counts and holds.
- `PendingAgents` and `NextDue` errors are unchanged: they are read at the
  poll interval (250 ms) and on wake signals, and `PendingAgents` logs each
  failure.

## Not proved

Not run on any computer. Whether the 1.2 cores on d@e were this loop alone was
not measured.
