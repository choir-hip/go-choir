---
id: 20261226T0528Z-ci-desk-protocol-reuse
recorded: 2026-12-26T05:28Z
who: ci-3b-implementer
kind: landing
p: 0.75
settle_by: 2026-12-29T00:00Z
evidence_source: the first main push after this lands whose plan names a reused run, read with gh run view --json jobs
status: settled
settled: 2026-12-26T07:32Z
outcome: true
evidence: main CI run 51913868651 (094e1eb2d, success; reusing lane CI 51906343887): (1) Desk Protocol Lock (job 160506112053) succeeded with Pick the lock-history base, Base checker over the head's locks, and Surface against its lock all success while Contract tests, golden corpus and extractor and Broker protocol fuzz (fixed time) concluded skipped; (2) Desk Protocol Lock completed in 40s (07:15:19Z to 07:15:59Z, well under 150s and down from 265s/326s on 51899962554/51889187932); (3) Boot Prune Unit Ordering (job 160506114866) concluded skipped in 0s and Go Vet + Test + Build (job 160508030036) succeeded.
brier: 0.0625
---
On the first main push after this lands whose Plan CI Lanes names a reused run, (1) Desk Protocol Lock succeeds with its contract-test and fuzz steps skipped and its lock step run, (2) that job takes under 150 seconds (265s and 326s on runs 51899962554 and 51889187932), and (3) if the reused run ran Boot Prune Unit Ordering successfully and nothing changed since selects guest_unit, that job is skipped and Go Vet + Test + Build succeeds.
