---
date: 2026-12-24
title: the source-set drain goes on past a spared page, and says why it spared revisions
class: red
---
What: `Standing: built`. `RetireTextureSourceSetsBacklog` ends when the candidate
scan reaches the end of its index, not on the first pass that retires nothing. It
also ends after 20 such passes in a row, on the first pass when a ref has no
document key, and on the ready check, the pass cap or shutdown as before. The rest
between passes is at least as long as the pass. A pass appends every revision it
verified; before, what did not fit in 10 ops was skipped although the scan had
moved past it. One `drain stopped=` line gives passes, revisions scanned and
retired, and a count for each spare reason, down to the field that differs. A
ref whose metadata moved its object id is matched by its occurrence, so the field
is named there too; an entity that differs shows as the ref's entity version.

Why: the live Paper logged one pass and nothing retired, with 16 to 20 GiB of
rows waiting. See
[the problem](../problems/paper-source-set-drain-retires-nothing-and-does-not-say-why-2026-12-24.md).

Proof: `internal/store/texture_source_set_drain_test.go`. Not proved on the live
Paper ([claim](../calibration/claims/20261224T0634Z-source-set-drain-names-one-dominant-cause.md)).

Conjecture delta: the drain stops early, and a class of production rows fails one
check. The first is fixed; the second is measured by this change, not repaired.

Protected surfaces: which verified rows a retire op names. The checks, the op's
format and its apply and replay are unchanged: apply asks the same questions and
only their answer carries a reason.

Evidence class: local tests only.

Heresy delta: repairs one silent refusal. Adds no switch.

Replaced: the stop on a pass that retired nothing, and the untyped spare result.

Undo: revert the commit. Ops already on a tape still replay, because the op and
its apply did not change.
