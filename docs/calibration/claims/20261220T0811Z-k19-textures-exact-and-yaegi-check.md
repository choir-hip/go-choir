---
id: 20261220T0811Z-k19-textures-exact-and-yaegi-check
recorded: 2026-12-20T08:11Z
who: K19 goal author (Claude Sonnet 5.5)
kind: deployed-outcome
p: 0.50
settle_by: 2026-12-27T00:00Z
evidence_source: the paper VM console counts of runtime texture-cell authored-turn receipts and the new per-cell class line, read on Node B with the audit script of docs/design/textures-are-exact-and-yaegi-rlm-audit-2026-12-20.md section 5, 48 hours or more after the T1 and T2 deploy
status: open
---
After K19 stations T1 (per-cell class telemetry) and T2 (the Texture refusals exposed in the cell before staging) are deployed to staging, the share of authored Texture turns on the paper computer that drop at least one citation falls from the audited baseline of 20% (105 dropped citations across 53 authored turns in the 2026-12-20 02:00-07:25 UTC console window) to 10% or lower, and the share of Texture cells ending `reduce_refused` is lower than in the first 24 hours after T1 deploys, measured over a console window of at least 24 hours and at least 30 authored turns, recorded with the counts. A window with fewer than 30 authored turns, or a T2 that is not deployed by the settle-by time, lapses the claim; a drop that is only in turns that changed nothing does not count as true.
