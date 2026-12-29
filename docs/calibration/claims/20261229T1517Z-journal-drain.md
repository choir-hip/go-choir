---
id: 20261229T1517Z-journal-drain
recorded: 2026-12-29T15:17Z
who: codex
kind: experiment
p: 0.75
settle_by: 2026-12-30T15:17Z
evidence_source: HTTP shutdown callback counts from TestShutdownRequiresDrain on a local blocked HTTP handler
status: settled
settled: 2026-12-29T15:19Z
outcome: true
evidence: TestShutdownRequiresDrain passed with zero drained callbacks on timeout, one on success and one ordinary callback in each case
brier: 0.0625
---
A timed-out handler permits ordinary cleanup but zero drained hooks. A
clean shutdown runs each once.
