---
id: 20261225T0348Z-mac-podcast-export-fills-the-backfill
recorded: 2026-12-25T03:48Z
who: claude
kind: runtime
p: 0.75
settle_by: 2026-12-31T12:00Z
evidence_source: corpusd's journal on Node B (`op=vector_import` lines for an operator file of podcast inputs) and `scripts/status-vectors` status lines after the deploy
status: open
---
The operator can export missing podcast inputs from the host route and import the
Mac's vectors without a refusal or a duplicate row. Test: after placing the first
podcast export file from `GET /internal/platform/vectors/podcast-export` in the
import inbox, the newest `op=vector_import` line records state=done with written
above zero and no row count above the 97,000-passage estimate, and the next
`scripts/status-vectors` shows `podcast_passages` embedded above it was before
the import with gap lower by the written number.
