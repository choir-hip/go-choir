---
id: 20261230T0801Z-k23-b2-megadoc-retire
recorded: 2026-12-30T08:01Z
who: lead
kind: landing
p: 0.80
settle_by: 2026-12-31T18:00Z
evidence_source: scripts/check-live-paper-health and Paper /api/runtime/observability store_composition after deploy
status: open
---
Deploying K23-B2 revision-indexed large-document `choir.source_ref` retirement (`source_ref.texture_revision_id` derived key) onto live Paper passes `scripts/check-live-paper-health` with 0 OOM kills, validates the new derived-key family cleanly, and reduces live Paper `choir.source_ref` rows by at least 500,000 rows (from 1,622,574 measured at 2026-12-30T07:20Z) without corrupting any `choir.source_entity` or changing restore `SchemaHash`/`ContentRoot`.
