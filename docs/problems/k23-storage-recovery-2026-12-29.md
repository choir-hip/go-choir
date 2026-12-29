# Storage recovery across diverged offline implementations

Standing: built | kind: happened | settled-by: local recovery tests

A trial merge of e39b6f81a8 into 7233599a9e reports 23 conflicts. Both
branches introduced offline replay. Taking the older implementation whole
would lose evidence conflict checks, report reconciliation and path safety.
Taking main whole leaves the durable adapter without transaction support.

Failure list before reconciliation: missing batch methods, ignored evidence
errors, inconsistent checkpoint reload, changed fixed-clock output, weakened
restore refusal, and incorrect totals for shared bodies. Run both branches'
tests against disposable data. Local parity cannot establish live recovery.

The combined crash suite panicked at publication.go while writing a support
citation. The durable constructor lacks main's evidence writer. Binding it
once to the guest would also let citations bypass staged rollback. Resolve
the active world-machine store at each write, preserving explicit refusals.

After the writer fix, TestProductionCaptureAdapterWithDisposableStore
refused b06-edition-1. Normalizing each arrival alone drops the preceding
evidence and previous clock from scenario v2. Use committed captures and
batch/edition clocks across reopen. Exact retries must remain idempotent.

## Clustering assessment before upstream review fixes

Eight hypotheses at e39b6f81a8 cluster around state visible outside its
validity boundary. Treat them as three families and test the boundaries
before changing production code.

1. Archive authority. An explicit startup refusal must survive a missing
   head or empty scope. A healthy reader with incomplete coverage may still
   use complete hot data. Keep policies are per tape operation in the
   producer. Reject disagreement at catalog admission. A record-only index
   rebuild must never claim tape coverage or install unchecked WAL state.
2. Restore ownership. Recovery must own closed files, preserve orphan
   backups, and retain its journal after cleanup errors. A committed
   replacement invalidates the prior catalog. Rollback must retain the
   original catalog. Test both, including interrupted cleanup.
3. Staged visibility. A rejected batch must contribute no new predicates.
   Successful commands must see prior staged receipts and heads. Preserve
   projection-intercept refusal for unsupported edge checks. Existing
   after_checkpoint and before_projection hooks exercise separate guest
   and projection commits. Verify both with cold reopen.

Remaining uncertainty includes production reachability, crash durability
and extension to previously persisted data. No reclamation follows.

## Durable v2 attribution

The durable implementation used registered research desk authorship and
v1 record prefixes while the fixture uses a separate investigator. Check
cast, report, obligation and recovery identities together, including the
interrupted guest commit before editorial commit. Do not adopt a v1 journal
under a v2 scope. These are disposable offline stores only.

By c70f8173eb, the integrated offline candidate includes privacy and clock
checks (2993da825d), distinct follow-up investigations for fresh requests
after pending or insufficient answers (ae86ab8c78), and checkpoint identity
and clean bootstrap checks (c70f8173eb). Cold reopen still walks every desk
chain and materializes projection history. Bounded recovery remains open.

### December 29 — sealed report integration

At a812bb67e9 TestOfflineMeasurementReconstructsSharedTextureBodiesAndRefusesCorruption
failed on 3,750 reconstructed bytes versus 700 stored bytes. The recovered
reader expands shared revisions while validation assumed inline bodies.
Check inline bytes against stored size, bind expansion to measured revision
counts and the sharing marker, and reject contradictory summaries. Do not
compute a share from reconstructed revisions and a stored-column denominator.
A comparable attribution for shared stores remains open.

### Inherited lookup and replay contracts

Review of c70f8173eb identified three identity mismatches. A valid opaque
record token can contain the text seg- by coincidence. Identical event bodies
can mask conflicting proof ordinals. The editorial reducer can also select
an obsolete manifest before the first live edge by creation time. Exercise
round trips, exact duplicate bindings and both manifest selection failures
before changing the offline readers. Creation-time ties are unspecified on
the host. Retain deterministic replay order on ties.

The isolated projection migration had a separate full-log decoder and could
certify a truncated log even after normal Apply refused it. A caller could
also commit a failed batch unless it explicitly rolled back. Test both paths.

### Batch error ownership

The prior rollback fix covered SQL failures but preflight cancellation and
invalid events could leave earlier writes committable. Treat the entire
ApplyWithExpectation call as a single failure boundary while a batch is open.
Test both early exits after one successful staged event, including persisted
event count after a caller attempts to commit. Red, projection only.

### Opaque lookup refusal

Red, host evidence transport. After event:read authorization the lookup
handler returned different HTTP responses for foreign and absent handles.
The HTTP contract should describe only records visible in the requested
computer. Preserve capability refusals before lookup, internal error
classification and the guest's fail-closed missing-record behavior. Test
identical post-authorization responses and distinct storage errors.

### Audit history and release review

At 6bb500b742 a checkpoint pins inbox positions but cannot independently
verify the batch digest or no-op body returned by a later lookup. A missing
accepted intent can look like an unseen batch. Hold activation until a
checkpoint proves both presence and absence for duplicate detection and
binds the ordered no-op history used in receipts. Preserve the fixed-state
anchor byte test and measure lookup costs separately from reopen costs.

Release review 1 (Gemini Helium, 4c813631ee through 3bb23863b0) supports
keeping security epoch 129 for the combined release. Record the thirteen
unconditional assessments separately from the two held for combined review
(2fc6ce834216 and fe5838f42bd5). A changed guest floor still requires cold
boot verification. The startup-refused archive worker and the audit history
hold remain functional blockers independent of this metadata.

Release review 2 (Gemini Helium) cleared the two remaining assessments
only for the combined candidate through 047f4c4164. That commit keeps
lookup responses scoped to one computer. The earlier b787b36eac1d
preserves permanent refusals on the two additional fallback paths.
Neither original change is approved in isolation.

The startup ordering correction passed the local race-enabled recovery
tests in both agentcore and autoputer at 70fca8c97b. The audit binding
candidate is under independent re-review. Neither result certifies a live
restore or a sealed Paper replay.
