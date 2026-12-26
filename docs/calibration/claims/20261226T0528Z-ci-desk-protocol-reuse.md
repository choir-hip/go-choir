---
id: 20261226T0528Z-ci-desk-protocol-reuse
recorded: 2026-12-26T05:28Z
who: ci-3b-implementer
kind: landing
p: 0.75
settle_by: 2026-12-29T00:00Z
evidence_source: the first main push after this lands whose plan names a reused run, read with gh run view --json jobs
status: open
---
On the first main push after this lands whose Plan CI Lanes names a reused run, (1) Desk Protocol Lock succeeds with its contract-test and fuzz steps skipped and its lock step run, (2) that job takes under 150 seconds (265s and 326s on runs 51899962554 and 51889187932), and (3) if the reused run ran Boot Prune Unit Ordering successfully and nothing changed since selects guest_unit, that job is skipped and Go Vet + Test + Build succeeds.
