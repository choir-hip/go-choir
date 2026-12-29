---
id: 20261229T2347Z-paper-restricted-header
recorded: 2026-12-29T23:47Z
who: lead
kind: experiment
p: 0.7
settle_by: 2026-12-30T23:55Z
evidence_source: Paper guest observability restricted to store_meta, header and elapsed time
status: settled
settled: 2026-12-29T23:51Z
outcome: true
evidence: Paper guest HTTP 200 at 23:49:16Z, restricted store_meta header 4096 B x 23601303 pages, freelist 0, mode 2. See paper-disk-growth-and-broken-wm-feedback-loops-2026-12-22.md.
brier: 0.09
---
A single existing restricted store_tables read returns page size, page count,
freelist count and vacuum mode without a header error on the running Paper.
