---
id: 20261230T0134Z-paper-guest-space
recorded: 2026-12-30T01:34Z
who: lead
kind: experiment
p: 0.68
settle_by: 2026-12-30T04:00Z
evidence_source: check-live-paper-health and authorized runtime observability after the guest sweep
status: open
---

On the first health and observability reading at least seven minutes after
Paper is observed on the K23 release or its descendant, the guest will be
healthy with WAL below 1 GiB and at least 8 GiB more available than the
01:31 UTC sample on be11389edeeb (14,641,164,288 available, 11,687,109,272
WAL bytes). A planned close also checkpoints. This measures guest space,
without attributing the result to a worker or asserting host space relief.
