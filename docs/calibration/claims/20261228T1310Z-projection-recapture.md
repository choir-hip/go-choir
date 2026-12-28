---
id: 20261228T1310Z-projection-recapture
recorded: 2026-12-28T13:10Z
who: lead
kind: experiment
p: 0.75
settle_by: 2026-12-29T13:10Z
evidence_source: disposable PostgreSQL scoped capture projection
status: settled
settled: 2026-12-28T13:11Z
outcome: true
brier: 0.0625
evidence: 'docs/evidence/scoped-recapture-20261228.log and exact ID assertions in the corresponding Go overlay.'
---
For a recaptured article with newer same-page foreign computer and owner
controls, CaptureByURL returns only the incoming capture. The related
batched canonical-key lookup returns both in-scope IDs and neither control.
