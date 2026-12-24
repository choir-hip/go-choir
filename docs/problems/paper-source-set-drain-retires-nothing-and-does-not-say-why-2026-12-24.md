# The Paper's source-set drain retires nothing, and does not say why

Date: 2026-12-24. State: the loop and the missing reasons are fixed in code, not deployed. The cause of the refusals is unknown.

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

## Remaining error

Which check refuses is unknown: the pass counted nothing. The fix logs a count
per fixed reason, and the next step is chosen from that line. If one reason
dominates, the loop fix alone frees almost nothing.
