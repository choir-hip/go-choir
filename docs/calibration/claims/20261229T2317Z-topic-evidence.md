---
id: 20261229T2317Z-topic-evidence
recorded: 2026-12-29T23:17Z
who: lead
kind: experiment
p: 0.75
settle_by: 2026-12-30T23:17Z
evidence_source: Independent lane CI on corrected receipt and routing regressions
status: settled
settled: 2026-12-29T23:57Z
outcome: true
evidence: https://github.com/choir-hip/go-choir/actions/runs/52639129968 passed on a1286e1c80. Limited to the replay controls at that commit, excluding subsequent cross-vertical density changes.
brier: 0.0625
---
The corrected lane will pass the required checks including newsroom
replay with the same-text vertical, question reuse, frozen judgment and
receipt-version assertions. Local test output alone cannot settle this.
