---
id: 20261230T0522Z-k23-wm-projected-cold-load
recorded: 2026-12-30T05:22Z
who: agent
kind: experiment
p: 0.75
settle_by: 2026-12-31T05:22Z
evidence_source: independent review and lane CI execution of objectgraph/worldmachine/store -race suites and separated unsampled timing + sampled heap non-race benchmarks on the projection in 4e8cc5be16be76c397763b5c61ece49f157b837a; never settled on author-run output
status: open
---

Implementing a narrow typed kind-scoped live projection
(`objectgraph.ProjectedScopeObject`, `ProjectedSnapshotStore`,
`SQLStore.ReadObjectSnapshotProjected`, `ScopedBackend.LoadScopeProjected`)
wired strictly into `worldmachine.Store.loadSnapshot` (leaving generic
`LoadScope` and `ReadObjectSnapshotFiltered` intact, closing the single
read-only SQLite transaction before canonical sort and JSON decoding, and
clearing each projected row slot as decoded) will:

1. Pass permanent `-race` tests in `internal/objectgraph`,
   `internal/worldmachine`, and `internal/store` covering custody checks
   (`checkReadKinds`), scope validation, `snapshotSem` slot serialization,
   `beforeSnapshot` WAL handoff, no-`ANALYZE` populated 256-ID plans, WAL
   checkpoint non-blocking during post-tx sort, timing/redaction/error
   wrapping/pre-and-post-sort cancellation, canonical logical-key collisions
   and first malformed-row error order, tombstone body-presence
   (`ErrMissingBody`), non-`SQLStore` fallback, and full `SnapshotCache`
   singleflight/pending-writes/invalidation/reset/isolation/parity semantics.
2. On a normal populated DB without `ANALYZE` (`GOMAXPROCS=2 -p=1`), with
   fresh single-connection read pool (`1.00 MiB` cache) per run and
   **separated** unsampled interleaved timing medians (`10` baseline vs `10`
   candidate runs after warmup) and sampled heap measurements (`4` vs `4`
   runs), show shorter median SQLite `tx_hold`, lower `total_alloc`, lower
   `mallocs`, lower sampled in-flight `peak_heap_alloc`/`peak_heap_inuse`, and
   identical `post_gc_retained` decoded `*worldmachine.Snapshot` (without
   extrapolating local warm-OS-cache timings to live Paper).
