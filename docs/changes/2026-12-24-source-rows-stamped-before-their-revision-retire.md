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

Why: on the live Paper all 3,464 scanned revisions were spared for `created_at`
alone, so none of the 16 to 20 GiB of historical rows went. See
[the problem](../problems/paper-source-set-drain-retires-nothing-and-does-not-say-why-2026-12-24.md).

Proof: `internal/store/texture_source_set_row_times_test.go`, which fails when the
planner is strict, when any time is excused, or when apply ignores the flag. Not
proved on the live Paper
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

Undo: revert the commit; retiring stops again. Rows already retired stay retired in
the store, and the marker form is read by the older build. An older build that
replays a tape with these ops ignores the flag and keeps the rows: the same
sources and refs, in more space, and a store witness that differs.
