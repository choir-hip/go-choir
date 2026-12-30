---
id: 20261230T0205Z-k23-snapshot-filtered-failure-timings
recorded: 2026-12-30T02:05Z
who: agent
kind: experiment
p: 0.90
settle_by: 2026-12-31T02:05Z
evidence_source: uncached Go 1.26.10 -race runs of internal/objectgraph, internal/worldmachine, and internal/store snapshot tests plus repo gates
status: settled
settled: 2026-12-30T02:06Z
outcome: true
evidence: Uncached Go 1.26.10 -race runs passed on branch from 5b6fc02617: full internal/objectgraph suite (150.870s), targeted TestReadObjectSnapshotFilteredFailureTimings (2.96s covering ST1 normal-path silence, ST2 phase=slot deadline_exceeded, ST3 phase=begin_tx read-pool timeout, ST4 phase=header_query sql_error, ST5/ST6/ST7 headers_scanned/kept/tombstone + partial body_batches/bodies_fetched/body_bytes + redaction of owner/computer/canonical IDs, metadata, body, unregistered kinds, and SQL), go vet across objectgraph/worldmachine/store, lockscope (0 new), check-test-hang-guards, and check-guest-floor-paths.
brier: 0.01
---
Adding focused failure-only aggregate timings to SQLStore.ReadObjectSnapshotFiltered
(slot wait, BeginTx, header query vs iteration, headers scanned/kept/tombstone,
body fetch duration/batches/count/bytes, commit, total, phase, safe err_kind,
and registered-only kinds summary) on a clean branch from 5b6fc02617 with zero
changes to locks, retention, timeouts, or SQL queries will pass all uncached
Go 1.26.10 -race tests and repo gates while proving:
1. Successful ReadObjectSnapshotFiltered calls emit zero log lines.
2. Failures in slot wait, BeginTx (read pool), header query, header iteration,
   and body fetch (including ErrMissingBody and mid-fetch cancellation) each
   attribute exact phase, err_kind, aggregate durations, header counts
   (scanned/kept/tombstone), and body fetch progress.
3. No sensitive inputs (owner_id, computer_id, canonical_id, metadata, body,
   unregistered kind names) and no SQL statements appear in the formatted
   failure log line.
Local disposable proof only; live 5b6fc02617 Paper timeout attribution requires
deploying this measurement commit.
