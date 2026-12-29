---
id: 20261229T1443Z-k23-updater-reader
recorded: 2026-12-29T14:43Z
who: codex
kind: diagnosis
p: 0.9
settle_by: 2026-12-29T16:00Z
evidence_source: count of failed epoch-7 missing-floor Apply and recovery subtests against 95b3792ae1
status: settled
settled: 2026-12-29T14:44Z
outcome: true
evidence: go test -count=1 ./internal/updater -run ^TestUpdaterMarkerFloor$ on 95b3792ae1 with tests only failed both floor0/epoch7 cases, Apply returned nil and recovery returned only the injected probe error
brier: 0.01
---
Both missing-floor epoch-7 cases in TestUpdaterMarkerFloor will fail on
the pinned implementation because the target is admitted.
