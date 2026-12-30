---
id: 20261230T0134Z-paper-guest-space
recorded: 2026-12-30T01:34Z
who: lead
kind: experiment
p: 0.68
settle_by: 2026-12-30T04:00Z
evidence_source: check-live-paper-health and authorized runtime observability after the guest sweep
status: settled
settled: 2026-12-30T01:55Z
outcome: true
evidence: Dec 30 01:55:41 UTC scripts/check-live-paper-health passed on 5b6fc026175a after boot. Authorized guest observability gave 67108864 WAL bytes and 26270461952 available, up 11629297664 bytes. The prediction was recorded locally after deployment started and before this reading.
brier: 0.1024
---

On the first health and observability reading at least seven minutes after
Paper is observed on the K23 release or its descendant, the guest will be
healthy with WAL below 1 GiB and at least 8 GiB more available than the
01:31 UTC sample on be11389edeeb (14,641,164,288 available, 11,687,109,272
WAL bytes). A planned close also checkpoints. This measures guest space,
without attributing the result to a worker or asserting host space relief.
