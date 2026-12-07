# A move learns the computer is busy only after the copy (2026-12-06)

Standing: governing | kind: exists | settled-by: a move of a busy computer that either waits for idle at the hold or says before the copy that it will need the override, and a receipt that ends in a final outcome when the move stops there

State, 2026-12-07: landed, not proved on staging: the busy read at the preflight, the wait at the hold and the final `busy` outcome are in code.

## Problem

The first move of the paper's computer to Node A (move `2e60b3353c5b`,
05:58 to 06:30 UTC) copied the whole image while the paper ran, then asked
the paper to hold, was told it was busy with one run, and stopped. The
paper never paused and stayed placed on home, which is the safe result.
But thirty-two minutes of copying were spent before the one check that
decided the move, and the move does not wait for idle: it ends.

Three things were left behind:

- The move's receipt still says `in_progress` although nothing is in
  flight.
- The placement row's reason still names the hold and the target, with a
  `holding@hold` marker, although the row is `placed` on home at the same
  epoch.
- The copied image stays on the target as an incoming file (128 GiB
  apparent).

## Evidence

- The receipt: `preflight` 10 s; `warm` 1,914 s (pass 1 137,438,953,472
  bytes in 1,708 s; delta 1 2.4 GB in 123 s; delta 2 35 MB in 82 s); no
  further step, no outcome.
- Home's controller log at 06:30:11: the guest's refusal, `running_runs` 1,
  no self-development operation, no live capsule, `holds_new_work` true,
  then "the computer is busy; the move waits for it to be idle". Nothing
  waited.
- Pass 1 read the image's full 128 GiB, not the 82 GiB allocated, at about
  80 MB a second.
- The paper is an always-on computer with scheduled work; a deploy
  restarts it while busy by standing policy. A move has no such policy:
  the override is a field of the request.

## Belief

The warm copy put a long step in front of a check that used to come
first. For a computer that is busy most of the time the plain move will
fail most times, each after the full copy. Either the hold should wait
(the guest holds new engineering while the ask is fresh, as it does for a
deploy's refresh, so asking again each minute converges), or the move
should ask the busy question before the copy and say then that it will
need the override. The receipt and the row's reason should be closed when
a move stops before the hold.

## Remaining error

Whether a second move reuses the incoming file or copies the image again
was not known when this was written; the second move (with the override)
will show it. Whether the stale `in_progress` receipt blocks anything is
unknown; the second move was accepted.
