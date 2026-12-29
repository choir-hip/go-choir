---
id: 20261229T1415Z-k23-review-repros
recorded: 2026-12-29T14:15Z
who: K23 recovery
kind: experiment
p: 0.8
settle_by: 2026-12-30T14:15Z
evidence_source: local uncached Go regression tests run before review fixes
status: settled
settled: 2026-12-29T14:19Z
outcome: true
evidence: TestStagedRejectedBatchLeavesNoPredicates, TestRetirementKeepPolicyPerOperation, TestGuestTxInboxReadsStagedReceiptAndHead and TestRestoreSwapOrphanPartitionWithLiveState failed before fixes.
brier: 0.04
---
At least three distinct upstream findings will fail a new regression
test on the merged implementation before correction.
