# K23 target reader compatibility

Standing: built | kind: happened | settled-by: disposable updater tests

The updater validates SQLite markers against its own registry and compares
the proposed reader only with the workspace floor. A restored database can
carry shared references before open repairs a missing or stale floor.

Cluster assessment. Apply, automatic recovery and pre-open repair all
depend on separating writer receipt 7 from feature reader 8. A missing
sidecar, stale sidecar and undeclared target expose the same gap. Use one
registry calculation on the actual markers and retain independent sidecar
enforcement. Baseline SPA staging has its own undeclared-epoch contract.

Failure list. Reject 7 and undeclared targets before staging or recovery
restart, including a marker introduced during a failed probe. Admit 8,
keep inline rollback, and never modify the workspace to make a check pass.
A floor written before activation must remain binding even without a marker.

M2. Activation deliberately persists the floor before DDL and the marker.
A crash can strand an inline store at 8. Keep a compatible reader and
retry activation under separate authority. The pre-open reason names the
only current elevated feature. Revisit that diagnostic before registering
another elevated feature. No floor reduction or change of write order.

A journal can record the recovery pointer swap before publishing restart.
If the marker changes in that gap, resumption must check the selected
reader again before restart. A published restart remains probe-only.
