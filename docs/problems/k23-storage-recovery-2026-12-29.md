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

Open separately: a pending or insufficient result can absorb new evidence
without another investigation or a revised canonical cast. Reopen walks the
full checkpoint chain for every desk and materializes projection history.
Bounded recovery and pending-research semantics remain unproved. The
privacy, arrival timing, snapshot identity and fresh-projection fixes are
being handled on separate branches and are absent from this pin.

### December 29 — sealed report integration

At a812bb67e9 TestOfflineMeasurementReconstructsSharedTextureBodiesAndRefusesCorruption
failed on 3,750 reconstructed bytes versus 700 stored bytes. The recovered
reader expands shared revisions while validation assumed inline bodies.
Check inline bytes against stored size, bind expansion to measured revision
counts and the sharing marker, and reject contradictory summaries. Do not
compute a share from reconstructed revisions and a stored-column denominator.
A comparable attribution for shared stores remains open.
