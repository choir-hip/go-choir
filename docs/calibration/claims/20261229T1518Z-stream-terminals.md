---
id: 20261229T1518Z-stream-terminals
recorded: 2026-12-29T15:18Z
who: provider worker
kind: diagnosis
p: 0.9
settle_by: 2026-12-29T17:00Z
evidence_source: failed TestStreamTerminal cases on ce7a2d9109 in provider and gatewayruntime
status: settled
settled: 2026-12-29T15:19Z
outcome: true
evidence: TestStreamTerminal failed chat/eof, messages/eof, responses/eof and gatewayruntime/eof on ce7a2d9109 before the patch
brier: 0.01
---
At least one premature EOF case will be accepted by each package on the integrated producer.
