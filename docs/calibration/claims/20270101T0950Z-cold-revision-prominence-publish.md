---
id: 20270101T0950Z-cold-revision-prominence-publish
recorded: 2027-01-01T09:50Z
who: codex
kind: landing
p: 0.88
settle_by: 2027-01-03T09:50Z
evidence_source: Paper boot timestamp, proxy and guest publication logs and published story records for the deployed build
status: open
---
During the first ten minutes from the first live Paper boot with this fix,
at least one story publishes and there are zero proxy
`platform publish fetch revision` timeouts or corresponding HTTP 502s.
Count failures and successful story publications over the same boot window.
