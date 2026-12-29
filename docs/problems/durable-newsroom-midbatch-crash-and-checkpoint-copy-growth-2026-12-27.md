# Durable newsroom mid-batch crashes and growing checkpoint copies (2026-12-27)

Status: reopened. TestFailedBatchRequiresReopen reproduced false acknowledgements and speculative evidence at all four checkpoint/projection boundaries. Interrupted capture identity, research attribution, isolation and growing deltas remain under review. Initial implementation by `docs/changes/2026-12-27-durable-newsroom-midbatch-crash-and-delta-checkpoints.md`;
offline deterministic proof only (no provider call, live data, deployment or
production boot wiring). Evidence: `3d0e810518` working tree and disposable
guest SQLite stores under `internal/newsroom` tests.

## Problem

The durable guest-store adapter (`3d0e810518`) only committed safely when the
process stopped cleanly between batches. A crash inside a batch could leave
worldmachine relations, editorial projection cursor, trajectory/learning
checkpoint records and research commitment records at different frontiers:

1. A crash before or after the batch intent, research precommit, research
   report, editorial projection commit or guest checkpoint commit exposed a
   cursor mismatch on reopen, refused a partially committed batch, or allowed
   the batch to be replayed from the old checkpoint (repeating research and
   accepted input).
2. A crash after a precommit or report left an orphaned open research
   obligation that reopen never closed, or closed repeatedly, or re-ran the
   research executor.
3. A crash after the guest checkpoint and before the editorial projection
   commit abandoned committed projection events; a crash after projection and
   before checkpoint left the derived projection ahead of canonical evidence.
4. An interrupted batch could lose its accepted input silently, or a changed
   body under the same batch/capture/commitment-record id could be accepted
   or silently ignored instead of refused.
5. Reusing one editorial projection file for another owner/computer/epoch/
   scenario mixed scope state instead of refusing.
6. Every batch wrote a new full engine snapshot plus full desk/front snapshots
   into commitment records, so checkpoint storage grew superlinearly with
   batch history (whole copies per batch).
7. The only way to avoid partial writes was a clean stop between batches;
   there was no durable transaction/replay boundary across guest worldmachine,
   commitment records, learning inbox, trajectory refs, editorial cursor and
   checkpoint.

## Belief

Existing guest objectgraph conditional batches (`PutBatchConditional`) and the
editorial projection's atomic transaction can carry one batch at a time:
stage every guest write against the real store and commit one conditional
batch transaction; hold one editorial SQLite transaction for the batch's
events and commit it after the guest checkpoint, catching the derived
projection up from the committed guest event journal on reopen. Persist a
canonical batch intent before work and keep precommit/report records as
separate content-checked canonical commits. Persist only baseline v1 plus
incremental deltas per batch (with append-only tails) instead of whole copies.
On reopen, close interrupted obligations and uncommitted batch intents once,
never resume or repeat research, and keep canonical evidence intact.

## Failure list covered by tests

See `internal/newsroom/durable_crash_test.go`:

- `TestDurableMidBatchCrashBoundariesReopenWithoutRepeatOrLoss` (before/after
  intent, precommit, report, checkpoint, projection; duplicate interrupted
  delivery and changed-id refusal; closure once; suffix parity).
- `TestDurableRecoveryClosureCommitCrashRetriesOnce` (before/after recovery
  closure commit).
- `TestDurableDuplicateDeliveryAndContentConflict` (duplicate delivery,
  no changed content under same batch/capture/commitment id).
- `TestDurableScopedIdentityIsolation` (shared guest store scopes, projection
  scope refusal, scenario-core refusal).
- `TestDurableCheckpointDeltasBoundedNotWholeCopies` (bounded delta records,
  no per-batch store copies, clean reopen parity).

## Remaining error

This remains an offline deterministic adapter on disposable/test-chosen guest
stores: no production boot/route activation, no live capture routing, no model
or provider call, no PostgreSQL host parity, and no two-seat review of N1/N2.

## Question identity on reopen

The durable executor uses the question text but ignores scripted answers.
The original scope covered neither. A changed question under an existing
key can change future casts despite a matching checkpoint. Require a
scope refusal for that case, preserve order independence and accept
edits to unused answers. This covers offline test stores only.

## Staged trajectory identity

CreateTrajectoryIfAbsent compared a subset of the record, so two different
lifecycle or settlement histories could be acknowledged as identical.
Exercise changed settlement rules, versions, sequences, terminal refs and
timestamps both before and after commit. Omitted generated timestamps on
a retry should reuse the original values. Refusals must leave the original
record readable.

### Independent requests after restart

The question key currently selects an interrupted run for coalescing. Check that a
new material capture opens a distinct investigation, that replay of the original
input does no work, and that both dispositions survive a second reopen. A second
crash must also close its own obligation exactly once. This is offline guest
recovery work (orange, rollback by reverting before any activation).

### Partial research reports

Recovery treats any nonempty summary as sufficient and loses the mapping of
request to desk, incident and capture. Interrupt after one report and after all
reports before checkpoint. Preserve all precommitted requests but attribute only
persisted reports. A substantive answer marked insufficient must stay insufficient.
Offline orange change, reversible before activation.

### First observation before a staged object write

A guest may read v1, lose a race to v2, then stage a stale update or delete.
The overlay currently takes the commit predicate from a second read at write
time. Reproduce with present and absent point reads, lists and filtered
snapshots. Require conflict and no companion write. This orange correction
targets object write conflicts only. Cross-object read dependencies, phantom
inserts and edge isolation need separate verification. Roll back by reverting
before activation.

### Concurrent staged edges

Edge writes bypass object predicates. Test insert-if-absent against a present
base edge, competing creation, list followed by a stale update, tombstoning,
and a second writer after staging. A losing batch must leave no companion row.
The offline guest uses direct SQLite. Do not let an intercepted projection
silently discard a new edge comparison it cannot transport.

### December 28 — conditions lost between observation and commit

Review found two paths where a decision depends on a base row yet the SQL
transaction can accept a different row or no row. A later explicit version
can disappear when the first observation only had a hash. A no-op insert
can also lose its object or edge to a purge. Test both with a companion write.
The common requirement is to keep every base dependency of a write decision,
including a decision to skip an insert. Overlay conditions still describe
intermediate staged values. Ordinary read-only scans remain outside this scope.

Conflict diagnostics can vary when several skipped edges disappear because
the check list is populated from a map. Require stable first-failure reporting
by edge ID, just as object conditions already sort by canonical ID.

### Reused questions

Review found that a changed run is always replaced wholesale. Tick-only
measurements miss request and reuse histories. Exercise fixed-width appends,
wire round trips, rewritten prefixes and incompatible bases separately.
A smaller wire delta does not constrain in-memory snapshot construction
or address incident snapshots.

### Changing incident histories

The same repeated-copy risk exists in desk IncidentsUpsert. Distinguish
an append to a growing incident from a rewritten field. Check mixed old
and new records, wrong bases and edits. Current trajectory readers also
mistake unknown nonempty schema names for untagged baseline snapshots.
Reject unknown schemas before allowing a new delta format.
