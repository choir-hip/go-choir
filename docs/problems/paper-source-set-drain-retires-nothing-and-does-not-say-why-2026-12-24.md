# The Paper's source-set drain retires nothing, and does not say why

Date: 2026-12-24. State: the loop and the missing reasons are fixed and deployed (`5b819da66`). The live line named the cause; its fix is deployed (`f909623db`) and rows retire since 12:30Z; the disk is not measured yet.

## Evidence

K23-B2 (`14d829f50`) is meant to retire about 3.83M historical
`choir.source_ref` rows, 16 to 20 GiB of the Paper's 94.2 GiB store. The only
live line since it deployed is `texture source set retirement: 0 ops in 1 passes
in 7.55s` (2026-12-24 05:37:01Z). The disk is 83.7% used.

## Belief

1. `RetireTextureSourceSetsBacklog` ended on the first pass that retired
   nothing. A pass sees at most 500 revisions of 50 documents, so one spared page
   ended the drain for a day, and a restart starts again from the same page.
2. That is probably not the whole cause. The scan is in document-id order, and
   most ids are random, so 500 refusals in a row are close to a sample of the
   store. Some check probably refuses production rows as a class.

## Cause, read on the live Paper (2026-12-24 09:16:35Z)

`drain stopped=barren passes=20 scanned=3464 retired=0
spared=ref_field_created_at_subsecond:2462,ref_field_created_at:1002`: every
scanned revision was spared for `created_at` and nothing else. The writer stamps a
turn's rows, then the store gives the revision its own, later time. The time is
not part of a row's identity or version, and the readers of the marker form have
answered with the revision's time since that form was written, so a retire op now
says that an earlier row time is accepted
([change](../changes/2026-12-24-source-rows-stamped-before-their-revision-retire.md)).
A row later than its revision is still spared: the live line does not say in which
direction the 1,002 differ, so some may remain.

## Remaining error, as first written

Which check refuses is unknown: the pass counted nothing. The fix logs a count
per fixed reason, and the next step is chosen from that line. If one reason
dominates, the loop fix alone frees almost nothing.

A lead from review, reproduced locally and not confirmed on the Paper: a turn's
rows carry the caller's time, and since `8c145dfaf` the store gives the revision a
later one (`texture_turn.go`, `lifecycle.go`). The projection uses the revision's
time, so such a row differs in `created_at` alone and would be counted as
`ref_field_created_at_subsecond`.

Two limits remain. The scan's position is held in memory, so when more than 20
passes at the front are all spared, a process that restarts before its second
daily wake never gets past them. And refs with an empty computer or revision id
are not candidates and are not counted.
