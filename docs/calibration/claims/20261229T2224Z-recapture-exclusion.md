---
id: 20261229T2224Z-recapture-exclusion
recorded: 2026-12-29T22:24Z
who: lead
kind: experiment
p: 0.8
settle_by: 2026-12-30T22:24Z
evidence_source: Disposable PostgreSQL TestScopedPriorExclusion exact candidate identities and count
status: settled
settled: 2026-12-29T22:25Z
outcome: true
evidence: TestScopedPriorExclusion on 8852cb82b5 with PostgreSQL 17 returned the two expected IDs in order at 19, 20 and 41, and zero for each unknown page
brier: 0.04
---
With two distinct prior reports at the same URL, current arrivals at
19, 20 and 41, a newer foreign owner, another computer and another URL,
excluding incoming IDs before limiting must recover both prior reports in
order on every fixture. A different URL with no history must return none.
URL equality provides evidence to inspect, never an incident identity.
