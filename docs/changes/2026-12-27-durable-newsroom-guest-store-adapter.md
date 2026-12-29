---
date: 2026-12-27
title: Durable guest-store newsroom trajectories and production-shaped capture adapter
class: orange
---
Class note: this adapter changed runtime behavior and APIs in
`internal/newsroom` and `internal/editorial`; the mutation class is corrected
from yellow to orange with rollback revert. The mid-batch crash and incremental
checkpoint follow-up is in
[2026-12-27-durable-newsroom-midbatch-crash-and-delta-checkpoints.md](2026-12-27-durable-newsroom-midbatch-crash-and-delta-checkpoints.md).
What: Extend `internal/newsroom` past the scripted-fixture/offline-prefix replay
with an additive durable adapter: `OpenDurable` opens a real disposable or
persisted guest store (`internal/store.OpenFresh`/`Open` SQLite state.db) and
backed worldmachine (`Store.WorldMachine`), persists Sports/Geography beat and
front editor `choir.trajectory` records plus snapshot checkpoints through the
existing learning inbox (`types.LearningRecord` with optional
`DeskTrajectorySnapshot`) and commitment-record ledger (`AppendCommitmentRecord`
for deduped research precommitment/reports), and reconstructs the current checkpoint
from the baseline and intervening deltas. Reopen still reads history
proportional to the chain length. Bounded recovery remains unproved. `CaptureAdapter.Submit` accepts
production-shaped `worldmachine.CaptureIngestInput` batches, normalizes them
through the existing batch validators, routes them through the same
deterministic desk policy, and retains references and public provenance in
guest worldmachine source metadata. Research now uses a deterministic
`EvidenceResearchExecutor` over durable captures instead of
`Scenario.Research` fixture answers; cross-desk equivalent questions produce
one deduped precommitment record and attributed per-desk reports. Clean reopen
writes nothing and performs no research call; persisted open obligations close
once as `interrupted by a restart` without resuming. Revision identity and
prediction subscription matches come from restored guest state, so duplicate
captures/reposts after reopen add no wake, revision, research call, or
duplicate match. `internal/editorial.Projection.Events` adds a read-only
canonical event-log reload for reproducible earlier-edition witnesses after
reopen. No new object kind, custodian, package desk activation, boot wiring,
network/provider call or live write is added.
Why: K27 N1/N2 require durable Sports/front desk trajectories, subscription
matched capture deltas, deduped cross-desk research precommitment and revision
identity before any paired holdout or production wiring. The offline replay
still depended on fixture answers and an in-memory prefix rebuild; see
[docs/problems/durable-newsroom-trajectories-are-fixture-and-in-memory-2026-12-27.md](../problems/durable-newsroom-trajectories-are-fixture-and-in-memory-2026-12-27.md).
Proof: Local bounded tests only, no provider/network call or live data:
`GOTOOLCHAIN=go1.26.10 GOMAXPROCS=2 GOFLAGS=-mod=mod go test -p 2 -count=1 ./internal/newsroom ./internal/editorial ./internal/types`
passes the original offline suite plus five durable tests with disposable guest
stores: `TestDurableGuestStorageTrajectoriesResearchAndRevisionIdentity`,
`TestDurableStopReopenIncrementalParityNoHistoryReplay`,
`TestDurableInterruptedObligationClosesWithoutRestoreOrRepeat`,
`TestProductionCaptureAdapterWithDisposableStore` and
`TestDurableSubscriptionMatchesOnlyCaptureDeltasAfterReopen` (plus existing
`TestSportsGeographyAndSeparateEventControls` and the rest of the original
suite). They prove guest SQLite persistence of worldmachine sources/events/
citations/settlements and revision events, Sports/front `choir.trajectory`
records pointing to learning-record snapshots, deduped one-cast cross-desk
research with attributed reports/reuse persisted in commitment records,
capture-derived (non-fixture) answers, clean reopen with no new
learning/worldmachine writes and no executor calls, exact receipt parity
between uninterrupted and stop/reopen incremental runs, witness reproduction
after reopen, persisted open-obligation closure as interrupted by a restart
without repeat, production-shaped adapter receipt parity against the scenario
path on a separate disposable store, and duplicate batch/capture/repost no-ops
after reopen including subscription matches only for new capture deltas. Not
proved: production boot/routing activation, PostgreSQL host parity, live
model-driven Research/front policy quality, paired holdout savings, K23
recovery proof, and N1/N2 two-seat review. Claim
`20261227T2210Z-k27-durable-newsroom-guest-store` remains open.
Replaced: The in-memory-only durable path of the offline replay for durable
mode; the original offline `Open`/`Resume` remains unchanged for backwards
compatible offline receipts. No production code path was replaced or wired.
Undo: Revert this change's commit; `OpenDurable`/`CaptureAdapter` and durable
state helpers are additive in `internal/newsroom`, the optional
`DeskTrajectory` field on `types.LearningRecord` is omitempty, and
`editorial.Projection.Events` is a read-only helper.
Protected surfaces: local disposable or test-chosen SQLite guest store and
editorial projection paths only; existing kernel-commons kinds
(`choir.trajectory`, `choir.commitment_record`, `choir.wm_*`) under their
existing writers; no tape/evidence, canonical Texture writes, route projection,
acceptance, provider calls, auth or privacy changes.
Limitations: The durable adapter remains offline/deterministic. There is no
live provider/model call, no production capture worker or boot hook, no
PostgreSQL platform parity, no live migration/activation, and no new package
desk or custodian. The clean-stop-only limitation recorded here was resolved by
[2026-12-27-durable-newsroom-midbatch-crash-and-delta-checkpoints.md](2026-12-27-durable-newsroom-midbatch-crash-and-delta-checkpoints.md),
which commits batches through one staged guest transaction plus one editorial
batch transaction, closes interrupted obligations once on reopen, and replaces
per-batch full checkpoint copies with incremental delta records.

### December 29 — evidence admission (red, offline only)

The adapter now rejects private and internal captures and malformed or
inverted clocks before storing the batch. Public references, provenance
and publication time participate in duplicate detection. Source metadata
no longer duplicates the title, body, questions and kind. This does not
erase earlier metadata or remove the content from the guest journal.
Registration conflicts are fatal. No authority or production wiring changes.

TestAdapterEvidenceAdmission, TestAdapterPublicProvenance,
TestAdapterLateWithoutTick and TestDurableRefusesDeskCollision exercise
refusal, cold retry, a late observation and conflicting desk identity.
A legacy batch digest without the original provenance may conflict on
replay. Preserve the original and investigate rather than rewriting it.
Undo by discarding the disposable candidate and store. No downgrade of
persisted data or claim of deployed verification.

### December 29 — shared research (red, offline only)

A pending or insufficient answer previously absorbed new material without
another investigation. Keep the prior cast immutable and open a distinct
attempt for fresh evidence. Bind requests to eligible captures, refuse
unsupported results and check the report against its cast on recovery.
The combined admission and research tests passed locally with Go 1.26.10
before the attribution merge. No live execution. Discard this candidate
to undo.
