---
id: 20261230T0032Z-maintenance-open
recorded: 2026-12-30T00:32Z
who: agent
kind: experiment
p: 0.75
settle_by: 2026-12-31T00:32Z
evidence_source: lane CI running internal/store including TestWALMaintenanceExistingOnly
status: settled
settled: 2026-12-30T01:26Z
outcome: true
evidence: Store race suite including missing file, zero initial busy timeout and unchanged rollback journal mode passed in lane CI 52650642032 on 5b6fc02617. No live relief inferred.
brier: 0.0625
---

The maintenance opener will refuse a missing file, preserve rollback journal
mode and start with zero busy timeout while the store suite passes.
