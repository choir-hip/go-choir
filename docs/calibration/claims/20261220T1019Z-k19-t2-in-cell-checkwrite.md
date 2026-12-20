---
id: 20261220T1019Z-k19-t2-in-cell-checkwrite
recorded: 2026-12-20T10:19Z
who: implementation sub-agent (DeepSeek v4.1 Flash via OpenCode)
kind: deployed-outcome
p: 0.60
settle_by: 2026-12-27T00:00Z
evidence_source: the paper VM console counts from the audit script of docs/design/textures-are-exact-and-yaegi-rlm-audit-2026-12-20.md section 5, and the per-cell class line, read on Node B 48 hours or more after the K19 T2 deploy
status: open
---
After K19 T2 (in-cell choir.CheckWrite running the commit's exact Texture validator and publish preview before staging) is deployed to staging, the share of authored Texture turns that drop at least one citation on the paper computer falls below the audited 20% baseline (105 dropped across 53 of 261 authored turns in the 2026-12-20 02:00-07:25 UTC window), and the share of Texture cells ending `reduce_refused` falls below its first-24-hours-after-T1 level, measured over a console window of at least 24 hours and at least 30 authored turns with the counts recorded. A window with fewer than 30 authored turns, or a T2 not deployed by the settle-by time, lapses the claim; a drop seen only in turns that changed nothing does not count as true.
