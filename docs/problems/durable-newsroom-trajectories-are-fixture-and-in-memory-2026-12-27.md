# Newsroom trajectories are fixture answers and in-memory prefix replay (2026-12-27)

Status: open; recorded before the durable guest-store adapter. Evidence is the
working tree at `9207ae59ae`; no live Paper data, provider call, network call
or production write was used. The durable adapter landed in `3d0e810518` and
its mid-batch crash and checkpoint-copy follow-up is recorded in
[durable-newsroom-midbatch-crash-and-checkpoint-copy-growth-2026-12-27.md](durable-newsroom-midbatch-crash-and-checkpoint-copy-growth-2026-12-27.md);
live provider/model wiring, paired holdout and review remain open.

## Problem

K27's offline replay (`internal/newsroom`) proves the Sports/Geography and front
editor policies, but it still fails the storage and machinery boundary that a
real desk trajectory needs:

1. Research answers come from a scripted `Scenario.Research` answer map rather
   than evidence held in the guest store, so the research desk is not exercised
   as a durable precommitment/report pair.
2. The world machine is an in-memory `objectgraph.MemoryStore` and desk
   trajectories, incidents, predictions, publications, revisions, nominations,
   editions and open obligations live only in Go maps.
3. `Resume` rebuilds the processed prefix by replaying every batch from the
   sealed scenario into a fresh engine, so every wake replays all history and
   calls the deterministic policy again.
4. Research casts/reports are returned in memory and never persisted through
   the existing commitment-record/learning machinery, and equivalent questions
   from two desks still produce two separate cast records inside one run.
5. Predictions and matches survive only as in-memory slices; there is no test
   proving an existing subscription matches only new capture deltas after a
   stop/reopen and does not refire old matches.
6. Revision identity is rebuilt from the scenario prefix on resume rather than
   loaded from guest storage; a duplicate or correction after restart has no
   proof against duplicate revision effects.
7. There is no production-shaped capture-to-desk adapter (`worldmachine.CaptureIngestInput`
   shaped captures to routed desk batches) exercised against disposable real
   guest stores (`store.OpenFresh` SQLite state.db).
8. Open obligations are reconstructed by replaying the prefix and closed after
   it; the durable path must close persisted open obligations as `interrupted by
   a restart` without resuming them or restoring in-flight work.

## Belief

An additive durable adapter in `internal/newsroom` can use a real guest store
(`internal/store.OpenFresh`/`Open`), the guest's worldmachine store
(`Store.WorldMachine`), existing `choir.trajectory` records, and existing
learning/commitment records (`types.LearningRecord` through the silent learning
inbox and `AppendCommitmentRecord`) to persist Sports/front trajectories,
capture deltas, deduped cross-desk research precommitment, and revision
identity. Stop/reopen then reads the latest checkpoint and trajectory refs
without replaying processed batches, matches only new captures, closes open
obligations once, and produces the same receipt as an uninterrupted run.

## Remaining error

This remains an offline deterministic adapter: no live provider call, no
production boot/route wiring, no live activation, no new custodian/kind and no
PostgreSQL host parity. The research executor is a deterministic local
evidence reader in tests, not a model-driven Research desk; real model-driven
editions, paired holdout scoring, K23 recovery proof and two-seat review of
N1/N2 remain before production wiring.

## Integration review at 3d0e810518

On the combined storage branch, the uncached newsroom, editorial and types
packages passed on disposable stores. These results are local observations.
The lane claim was absent from main at test time and cannot count as a
prospective forecast for this run.

Two issues block a live capture worker. First, persistDurable writes the
engine record and individual trajectory pointers separately, after world
and editorial writes. A crash can leave different recovery positions.
Second, captureEngineSnapshot serializes all prior wakes, editions, captures
and publications under a new record ID every batch. With a fixed amount of
new evidence per batch, repeatedly copying the entire growing prefix can
produce quadratic cumulative writes. No production cost has been measured.

Inject a failure at every write boundary and compare reopened evidence,
commitments and edition witnesses. Measure stored bytes and new research
calls as batch count doubles. Require one durable disposition per accepted
capture and no replay of a crashed research call before live integration.

### December 29 — capture admission and replay identity

At c46e5b3422 the adapter dropped privacy labels and body references,
silently defaulted malformed clocks and let publication time overwrite
explicit availability. Durable mode copied raw capture text to source
metadata. The common defect was losing evidence constraints in conversion
before checking the whole batch. A failed batch must leave no new intent,
research or capture. A replay with changed public provenance must conflict.
The earlier branch also accepted conflicting desk registrations. These are
offline adapter findings. No production exposure has been established.

Refuse unsupported private and internal inputs. Treat the source's publication,
availability, delivery and batch clocks separately. Match identical retries
before enforcing forward progress for new batches. Keep old records intact.
A previously lossy digest cannot authenticate newly supplied provenance.
