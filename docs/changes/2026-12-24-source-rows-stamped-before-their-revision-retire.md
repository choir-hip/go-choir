---
date: 2026-12-24
title: source rows stamped before their revision now retire
class: red
---
What: `Standing: built`. A `texture_source_set_retire_recorded` op carries
`accept_earlier_row_times`. With it, a stored `choir.source_ref` or
`choir.source_entity` row whose `created_at` is earlier than its revision's is
verified against its own time; every other field must still equal the revision's
projection. The planner sets it on every op it writes. A row later than its
revision, or without a time, still spares the whole revision.
A store being rebuilt from its tape now validates its derived keys once, before
the first such op it applies. Without them each op scans every `choir.source_ref`
row twice (review estimated 15 s a scan at 3.8 million rows), and a drain writes
thousands of ops. Each pass that retires logs its slowest op.

Why: on the live Paper all 3,464 scanned revisions were spared for `created_at`
alone, so none of the 16 to 20 GiB of historical rows went. See
[the problem](../problems/paper-source-set-drain-retires-nothing-and-does-not-say-why-2026-12-24.md).

Proof: `internal/store/texture_source_set_row_times_test.go`, which fails when the
planner is strict, when any time is excused, or when apply ignores the flag. The
live Paper appended its first such ops from 12:30Z on 2026-12-24: 32 ops, 611
revisions by 12:37Z, where none had retired before. One op took 16.9 s, the
others at most about 1 s; later samples showed such operations waiting for
another writer ([record](../problems/the-front-desk-forecast-is-rewritten-whole-for-each-new-topic-2026-12-24.md)). Whether the disk falls is still open
([claim](../calibration/claims/20261224T0922Z-paper-source-rows-retire-and-disk-falls.md)).

Conjecture delta: the refusal was a comparison stricter than the readers need.
What is lost from the live store is each row's own time, seconds before its
revision's; the tape keeps it. After retirement the readers answer the revision's
time, as they do for every revision written in the marker form.

Protected surfaces: which rows a retire op deletes, the op's format, and replay.
An op without the flag is applied as before, so tapes already written replay to
the same state.

Evidence class: local tests; the cause is a live reading.

Heresy delta: none introduced. Adds no switch: the flag records what the op means.

Replaced: the exact `created_at` comparison, for new ops.

Undo: the drain has written such ops on the Paper since 12:30Z on 2026-12-24, so the
commit must not be reverted whole there. Once such an op is written, do not revert the whole commit. Stop
the planner setting the flag (or stop the drain) and keep the apply that honours
it. A build without that apply, whether by revert or by a rollback to a release
between `14d829f50` and this change, still serves the live store correctly, because it reads the marker form.
But it replays these ops without retiring the rows, so a restore from a base older
than the drain to a checkpoint after it is refused for a different witness. It
ignores the flag silently; nothing on the tape stops it. A release older than
`14d829f50` does not know the op and refuses the batch, and one older than
`09668398b` cannot read the retired revisions at all. The tape loses nothing: a
build with this apply restores it. Before the first such op, revert the commit.
