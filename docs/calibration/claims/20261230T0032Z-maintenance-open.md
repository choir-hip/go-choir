---
id: 20261230T0032Z-maintenance-open
recorded: 2026-12-30T00:32Z
who: agent
kind: experiment
p: 0.75
settle_by: 2026-12-31T00:32Z
evidence_source: lane CI running internal/store including TestWALMaintenanceExistingOnly
status: open
---

The maintenance opener will refuse a missing file, preserve rollback journal
mode and start with zero busy timeout while the store suite passes.
