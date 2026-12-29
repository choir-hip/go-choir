---
id: 20261229T1407Z-k23-recovery-parity
recorded: 2026-12-29T14:07Z
who: K23 recovery
kind: experiment
p: 0.65
settle_by: 2026-12-30T14:07Z
evidence_source: exit status of uncached local Go suites for newsroom, editorial, isolatedmigration, versionfence, historyread and storeoffline
status: settled
settled: 2026-12-29T14:16Z
outcome: true
evidence: Go 1.26.10 test -count=1 passed all six named packages together including newsroom in 41.649s and nine additional packages.
brier: 0.1225
---
After reconciling the two branches, all six suites will pass together
on disposable local data before handoff. This predicts integration only.
