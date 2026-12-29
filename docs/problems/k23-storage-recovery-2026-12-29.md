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
