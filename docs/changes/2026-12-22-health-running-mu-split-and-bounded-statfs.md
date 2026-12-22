---
date: 2026-12-22
title: /health no longer waits on run lifecycle commits or a stalled statfs
class: orange
---
What: `runningMu` is split. `runTransitionMu` serializes lifecycle transitions
across SQLite and the tape commit; `runningMu` is a leaf lock over the map of
running activations. `/health`'s `statfs` is a single shared flight, cached 5 s
and bounded by the store budget.

Why: the Paper VM's `/health` hung behind a tape commit and the VM was rolled
back to a 2026-12-07 release. See
[the problem record](../problems/paper-health-blocked-on-running-mu-during-tape-commit-2026-12-22.md).

Proof: not proved on staging yet. Local tests under `-race` cover `/health` with
the transition lock held, a slow statfs, lock serialization, the sweeps that
wait for an admission in flight, and `Stop` not waiting for the lock. The whole
`internal/agentcore` suite passed locally without `-race` before the `Stop`
revision; after it only the targeted tests ran locally.

Replaced: one mutex for both lifecycle serialization and the running map, and an
unbounded statfs in the handler.

Undo: revert the commit.
