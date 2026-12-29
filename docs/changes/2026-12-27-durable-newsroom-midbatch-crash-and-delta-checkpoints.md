---
date: 2026-12-27
title: Durable newsroom atomic batch crash recovery and incremental delta checkpoints
class: orange
---
What: Add an in-memory staged guest transaction (`internal/objectgraph.StagedStore`
+ `internal/store.GuestTx`) that overlays reads on the real guest store and
flushes all staged worldmachine objects/edges, commitment records, the combined
learning-inbox checkpoint command and trajectory subject-ref updates in ONE
existing `SQLStore.PutBatchConditional` SQLite transaction. Add one-batch
editorial transactions (`BeginBatch`/`CommitBatch`/`RollbackBatch`, with
`Cursor`/`Events`/`Witness` reading the open transaction) and projection scope
binding (`BindScope`) in `internal/editorial`. Persist a canonical
`newsroom:batch:<id>` intent commitment record before processing; keep research
precommit and report records as separate content-checked canonical commits
(refusing a changed body under the same record id); refuse changed content
under the same batch or capture id. Replace per-batch full engine/desk/front
checkpoint records with a one-time baseline v1 plus incremental delta records
(append-only tails for wakes, projections, editions, lessons, scores,
nominations, no-ops, incidents and other logs; map upserts/deletes for mutable
collections; append-only publication revisions), carrying the batch's
canonical projection events in the engine delta journal. On reopen reconcile
the editorial projection from the committed guest journal (never discarding
canonical evidence), restore the delta chains, close persisted open
obligations and uncommitted batch intents once as `interrupted by a restart`,
record `InterruptedBatchRecord` and surface it on the receipt, and never
resume a crashed run or repeat research. `ProcessBatch` runs the same
deterministic policy core inside this transaction; the offline path is
unchanged. No production boot hook, live capture route, new object kind,
custodian, package desk activation, provider/network call or live write.
Why: The adapter in `3d0e810518` only tolerated clean stops between batches and
wrote full checkpoint copies each batch; a mid-batch crash across guest
worldmachine, editorial cursor, trajectory/learning checkpoint and commitment
records was refused or replayed, and checkpoint storage grew superlinearly
([problem](../problems/durable-newsroom-midbatch-crash-and-checkpoint-copy-growth-2026-12-27.md)).
This continues K27 N1/N2 durable trajectories and capture adapter work before
any paired holdout or production wiring. Class correction: the earlier adapter
change touched runtime behavior/APIs and is recorded as orange with rollback
revert; this follow-up is orange as well.
Proof: Local bounded deterministic tests only, disposable guest SQLite stores,
no provider/network call, live data or push:
`GOTOOLCHAIN=go1.26.10 GOMAXPROCS=2 GOFLAGS=-mod=mod go test -p 2 -count=1 ./internal/newsroom ./internal/editorial ./internal/types`
passes the original offline suite, the earlier five durable tests and the new
tests in `internal/newsroom/durable_crash_test.go`:
`TestDurableMidBatchCrashBoundariesReopenWithoutRepeatOrLoss` (injected
interruptions at before/after batch intent, precommit, report, checkpoint and
projection; canonical precommit/report evidence intact; interrupted input
intent retained; duplicate interrupted delivery no-op and changed content
refused; obligations closed once; no repeated research; clean suffix receipt
and edition-witness parity for committed crashes),
`TestDurableRecoveryClosureCommitCrashRetriesOnce` (before/after recovery
closure commit), `TestDurableDuplicateDeliveryAndContentConflict`,
`TestDurableScopedIdentityIsolation` (shared guest store scopes, projection
scope refusal, changed scenario refusal) and
`TestDurableCheckpointDeltasBoundedNotWholeCopies` (engine/desk/front delta
records bounded and not whole copies; clean reopen parity). Focused
`internal/store` replay/worldmachine tests also pass. Not proved: production
boot/routing activation, PostgreSQL host parity, live model-driven Research/
front policy quality, paired holdout savings, K23 recovery proof, and N1/N2
two-seat review. The [local test scope](../evidence/newsroom-crash-test-scope-2026-12-27.md) is retrospective.
Replaced: The clean-stop-only durable batch path and per-batch full
engine/desk/front checkpoint writes of `3d0e810518`. Legacy full-snapshot
records remain readable on reopen; no production code path was replaced or
wired.
Undo: Revert this change's commits; the staged guest/editorial transaction
primitives and delta checkpoint state are additive, the old full snapshot
format is still accepted on open, and the offline `Open`/`Resume` path is
unchanged.
Protected surfaces: local disposable or test-chosen guest SQLite store and
editorial projection paths only; existing kernel-commons kinds
(`choir.trajectory`, `choir.commitment_record`, `choir.wm_*`) under their
existing writers; no production tape/evidence, canonical Texture writes, route
projection, acceptance, provider calls, auth or privacy changes.
Limitations: The durable adapter remains offline/deterministic with no live
provider/model call, no production capture worker or boot hook, no PostgreSQL
platform parity, no live migration/activation and no new package desk or
custodian. A batch interrupted before its atomic guest checkpoint is recorded
as interrupted with its input intent retained and its obligations closed; it
is not resumed. Reopen of committed state catches up only the derived
editorial projection from the canonical guest journal.

Review correction. After an intent write is attempted, a batch error now
requires close and reopen. The same engine refuses further submissions and
witnesses and returns no usable receipt, archive or projection events.
Previously a retry could acknowledge speculative state. TestFailedBatchRequiresReopen
failed at four boundaries before the fix. The full local newsroom suite passed
afterward. Revert this correction to undo it. Interrupted identity and attribution,
concurrent isolation and growth of active incident records remain unproved.

Interrupted input identity. Rebuild a separate duplicate index from validated
interrupted intents on reopen. This prevents a new batch ID from replaying the
same capture without admitting unpublished input to research. A changed ID
and unchanged source content count as a repost. Changed reporting at that URL
under a new capture ID remains eligible. The failure-first regression observed
a new incident and one research call before this change. The full local
newsroom package passed, including four redeliveries across reopen. This is
offline proof only. Revert the identity change to undo it.

### Research scope correction

A changed question previously reopened a durable scenario silently. The
checkpoint and projection now bind the question text by key, ignoring
fixture order and scripted answers. TestDurableQuestionScope first failed
with a nil error and then passed in the full newsroom and editorial suites.
Earlier disposable stores with configured questions lack this binding and
will refuse reopen. Keep them intact and use fresh paths for a new replay.
No live migration or activation. Revert this correction to restore the
previous scope calculation.

### Repeated trajectory creation

GuestTx now checks the complete serialized trajectory when its ID exists.
It previously compared only identity, kind, status and subject refs.
Omitted creation and update times reuse the stored values. Sixteen staged
and committed conflict assertions failed before the correction and passed
after it, together with the full newsroom suite. This does not establish
isolation against a concurrent writer. Revert this correction to undo it.

### Fresh research after an interrupted investigation

The offline guest adapter now retains each closed investigation in receipt
order and derives the latest run per question when restoring a checkpoint.
A new material request after interruption creates a separate batch-specific
cast and obligation. Recovery and duplicate delivery never start research.
Previously the new request attached to a closed run indefinitely.

The new regression failed before the change when fresh evidence returned
success without reaching precommit. It now exercises two successive crashes
after precommit, original input replay, a fresh completed investigation and
another reopen. It requires three run identities, two distinct closure IDs
and one executor call. No provider or production path was activated.
Revert before activation and recreate disposable test stores to roll back.
Full uncached newsroom and editorial suites passed locally with the Go race detector.

### Partial report recovery

The offline adapter saves the original desk requests in the versioned cast
observation. Each report records its capture and the executor's sufficiency
verdict. Reopening reconstructs request justifications and credits only the
committed reports. Conflicting evidence, wrong captures and missing verdicts
on new reports cause recovery to refuse. Older interrupted records lack
request details and retain an unproved verdict (false).

Before this change a nonempty insufficient answer became sufficient and
both requests disappeared after a crash. A separate failure demonstrated
that two reports could disagree on evidence. The fixtures exercise one and
two committed reports across two reopens. No production activation. Revert
before activation and recreate disposable stores to undo this format change.
Full uncached newsroom and editorial suites and focused crash/recovery tests under the race detector passed locally.

### Protect the first observed object version

The staged guest overlay now retains version, content hash and tombstone
permission at first observation, including point misses and rows returned
by lists and snapshots. Only writes and explicit conditions add SQL
predicates. Previously the write could adopt a competing writer's version.

All six stale-update fixtures committed before the fix. The focused race
suite now refuses them without leaking the companion write and still accepts
an uncontended batch. This provides optimistic checks for written objects,
not snapshot isolation. Revert before activation to undo it.

### Concurrent edge checks on the disposable guest

Local staged edges now retain the first observed row, including metadata and
deletion state. Commit compares it in the same SQLite transaction as the
object checks. Insert-if-absent respects existing rows. Intercepted targets
refuse staged edge writes because projection cannot carry these predicates.
Ordinary direct writes are unchanged. This does not protect list phantoms.

Seven edge checks failed before the change. Staged object and edge race
tests passed after it. Full uncached objectgraph, newsroom and store tests
passed locally. No live activation. Revert before activation to undo.

### December 28 — retain conditional and skipped-insert decisions

Staged base conditions incompatible with the first observation now return
ErrConflict during staging, including explicit version or hash constraints
that would otherwise turn into wildcards. Predicates over staged intermediate
values still check the overlay. Skipped object and edge inserts now retain a
commit check so a purge cannot leave a companion write committed alone.

Three TestStagedDecision cases accepted stale commits before this change.
The focused TestStaged suite passed afterward, including the overlay control.
This covers direct local guest SQL only. A caller receiving a conflict must
discard the stage. No live change or general snapshot isolation is claimed.
Revert this commit to undo the additional predicates.

The uncached objectgraph, newsroom and store suites passed after the guard
change. Independent review found no blocker. Three subsequent runs with nine
purged edges reported different first conflicts (s, y, t). Sorting a private
copy of the edge checks by ID now gives the same first conflict, a, in ten
runs. Uncached objectgraph and newsroom passed again. The sort changes
diagnostic order only. Revert the sorting commit to restore prior ordering.
