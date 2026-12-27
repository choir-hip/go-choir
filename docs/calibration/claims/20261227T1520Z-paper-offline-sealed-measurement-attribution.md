---
id: 20261227T1520Z-paper-offline-sealed-measurement-attribution
recorded: 2026-12-27T15:20Z
who: implementation sub-agent
kind: experiment
p: 0.65
settle_by: 2027-01-10T00:00Z
evidence_source: A complete JSON report from cmd/choir-store-measure run on an isolated sealed copy of the Paper state.db, naming snapshot identity and head, with exact physical reconciliation
status: open
---
The first complete offline sealed measurement of the Paper's state.db will
reconcile every page and byte exactly (table/index b-tree, overflow, freelist
and unattributed/other categories equal page_count and file_bytes) and its
distinct logical per-kind payload estimates will put `choir.event`,
`choir.source_ref`, `choir.texture_revision` and `run_memory_entries` together
above 50% of all logical payload bytes in the report. This is a composition
claim, not a growth claim: one reading cannot show growth, and logical payload
is not physical kind size. A refused or incomplete reading, a failed
reconciliation, or a combined logical share at or below 50% makes the claim
false; missing sealed-copy evidence by the settle-by is lapsed. Evidence cannot
be authored by this change; it is the later filed isolated-copy JSON report
(no live Paper VM query).
