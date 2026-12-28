---
id: 20261228T1236Z-cold-recapture
recorded: 2026-12-28T12:36Z
who: lead
kind: experiment
p: 0.85
settle_by: 2026-12-29T12:36Z
evidence_source: disposable event index cold rebuild test
status: settled
settled: 2026-12-28T12:37Z
outcome: true
brier: 0.0225
evidence: 'docs/evidence/cold-recapture-20261228.log shows 1502 mappings in both runs and 2 versus 0 visible seed URLs.'
---
After 1500 newer stored events but fewer than 3000 newer memberships, a
reloaded index will still have the seed capture in byCapture but neither
of its URLs in the loaded event views. The warm index will retain both.
