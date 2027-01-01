---
id: 20270101T0950Z-cold-revision-prominence-publish
recorded: 2027-01-01T09:50Z
who: codex
kind: landing
p: 0.88
settle_by: 2027-01-03T09:50Z
evidence_source: Paper boot timestamp, proxy and guest publication logs and published story records for the deployed build
status: settled
settled: 2027-01-01T11:55Z
outcome: false
evidence: On 89a6b77d2b9e (boot 10:29:36Z), proxy logged 0 platform publish fetch revision timeouts/502s (down from 32) and Paper published 4 cold-boot story revisions in 3.3 minutes (10:41:11Z-10:44:28Z), but the first publish landed at 11m35s post-boot, missing the strict 10-minute boundary.
brier: 0.7744
---
During the first ten minutes from the first live Paper boot with this fix,
at least one story publishes and there are zero proxy
`platform publish fetch revision` timeouts or corresponding HTTP 502s.
Count failures and successful story publications over the same boot window.
