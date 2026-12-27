---
id: 20261227T1455Z-exact3-constrained-fit
recorded: 2026-12-27T14:55Z
who: lead
kind: experiment
p: 0.9
settle_by: 2026-12-30T14:00Z
evidence_source: Swift replay of the Port Live 16 queue and layout callback with synthetic bounds
status: settled
settled: 2026-12-27T14:56Z
outcome: true
evidence: Swift synthetic replay observed second-fit counts 0 then 1 after detach, both controls 1 then 1.
brier: 0.01
---

With first height constrained to 200 instead of 336 at unchanged width,
the second fit stays pending through repeated layout and runs exactly once
after detach. Compare matching-height and width-change controls. This
checks the provider logic only. It cannot establish device frequency.
