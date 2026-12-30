---
id: 20261230T0605Z-k23-b2-retire-observability
recorded: 2026-12-30T06:05Z
who: agent
kind: experiment
p: 0.85
settle_by: 2026-12-31T06:05Z
evidence_source: independent review, lane CI -race runs of internal/store and internal/agentcore observability suites, and live GET /api/runtime/observability reading after deploy; never settled on author-run output
status: open
---

Recording the last completed/stopped K23-B2 Texture source-set retirement drain
in memory inside `RetireTextureSourceSetsBacklog` (zero extra SQL, zero
retention changes) and exposing it as `texture_source_set_retirement` on
`GET /api/runtime/observability` will:

1. Distinguish absent (`wakes: 0`, `last_drain` omitted) from a completed
   zero-retired drain (`wakes >= 1`, `last_drain` present with UTC timestamps,
   closed-enum `stopped`, `passes`, `ops`, `scanned`, `retired`, and bounded
   closed-vocabulary `spared` counts), and omit the field entirely on nil store.
2. Enforce strict redaction and cardinality bounds (no raw error strings, no
   canonical/document IDs, no SQL, defensive copies on read), remain safe across
   `Close()`, reset cleanly with generation protection on `Reopen()`, and pass
   `-race` concurrency tests in both `internal/store` and `internal/agentcore`.
3. Leave all existing B2 retirement eligibility, cursor, spare, replay, and
   vacuum behavior untouched.
