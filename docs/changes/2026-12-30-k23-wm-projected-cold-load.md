---
date: 2026-12-30
title: Narrow typed objectgraph projection for World Machine SQLStore cold snapshot loads
class: red
---
Standing: built | kind: happened | settled-by: local -race unit/contract suites (objectgraph, worldmachine, store) and separated unsampled timing + sampled heap non-race overlay runs on the projection in 4e8cc5be16be76c397763b5c61ece49f157b837a; independent two-seat review, lane CI, and deployed proof still required

What: Added a narrow optional live-only projection in `internal/objectgraph`
(`ProjectedScopeObject`, `ProjectedSnapshotStore`,
`SQLStore.ReadObjectSnapshotProjected`, `ScopedBackend.LoadScopeProjected`) and
wired `worldmachine.Store.loadSnapshot` (`internal/worldmachine/store.go`) to
use it for `SQLStore` cold loads while leaving generic
`ScopedBackend.LoadScope` and `SQLStore.ReadObjectSnapshotFiltered` intact:

1. `SQLStore.ReadObjectSnapshotProjected` (`internal/objectgraph/sql_store.go`):
   - Preserves `readObjectSnapshotFilteredCalls`, `checkReadKinds` custody
     checks, scope & non-empty `kinds` validation, `acquireSnapshotSlot`
     serialization, `beforeSnapshot` WAL maintenance handoff, single `ReadOnly`
     transaction isolation, covering-index `obj_id` collection
     (`idx_og_objects_kind_owner_computer`), ascending `256`-rowid `LEFT JOIN
     og_bodies` batches, `ErrMissingBody` checks on **both** live and
     tombstoned headers, and redacted failure-only aggregate timings
     (`SnapshotFilteredFailureTiming` / `safeRegisteredKindSummary`).
   - Projects only `h.obj_id, h.canonical_id, h.object_kind, h.content_hash,
     h.tombstone, b.obj_id, b.body` (`72 B` `ProjectedScopeObject` vs `216 B`
     `Object`, omitting unused `metadata` and 6 unused header columns) and
     drops tombstoned headers only after `b.obj_id` presence verification.
   - **Closes the SQLite `ReadOnly` transaction (`tx.Commit()`) BEFORE
     restoring `canonical_id ASC` order** (`slices.SortFunc`, preserving
     `snapshotBeforeSortHook` / `snapshotAfterSortHook` and pre/post-sort
     cancellation under `phase=canon_sort`), so WAL checkpointing is not pinned
     during canonical sorting or caller JSON decoding.
2. `ScopedBackend.LoadScopeProjected` (`internal/objectgraph/wm_backend.go`):
   - Routes directly to `ProjectedSnapshotStore` when implemented (eliminating
     `LoadScope`'s second `out []Object` slice copy), and falls back cleanly to
     `LoadScope` for non-`ProjectedSnapshotStore` implementations (`MemoryStore`,
     `FilteredSnapshotStore`-only wrappers).
3. `worldmachine.Store.loadSnapshot` (`internal/worldmachine/store.go`):
   - Calls `s.backend.LoadScopeProjected` (preserving `"load worldmachine
     scope: %w"` error wrapping) and clears each slot (`rows[i] =
     objectgraph.ProjectedScopeObject{}`) immediately as it decodes via shared
     `decodeSnapshotObject`, preserving canonical logical-key collision order
     and canonical first malformed-row error identity.

Red ceremony:
- **Conjecture delta:** Eliminating unused header column reads (`metadata` + 6
  columns), `LoadScope`'s duplicate `[]Object` slice, and open-tx canonical
  sorting cuts SQLite read-tx hold duration and cold-load heap/allocation
  amplification without sacrificing canonical ordering or `SnapshotCache`
  invariants.
- **Protected surfaces:** `internal/objectgraph` read custody (`checkReadKinds`),
  `snapshotSem` slot, `beforeSnapshot` WAL gap handoff, `ErrMissingBody`
  integrity, redacted failure timings, and `internal/worldmachine`
  `SnapshotCache` consistency/isolation. No `nix/guest-security-surfaces.txt`
  host/tap surface touched.
- **Evidence class:** Local `-race` unit/contract suites (`GOMAXPROCS=2 -p=1`)
  + separated unsampled timing (`n=10+10`) and sampled heap (`n=4+4`) non-race
  overlay runs on a normal populated no-`ANALYZE` DB with fresh single-connection
  read pool per run. **Not** live/staging proof; zero extrapolation to live Paper.
- **Heresy delta:** Adds one narrow optional read interface strictly for typed
  cold loads instead of altering generic `ReadObjectSnapshotFiltered` or
  streaming inside an open SQLite read transaction.
- **Ring-Expedite:** unblocks K23 World Machine cold-load heap amplification and
  SQLite WAL read-tx pin duration.

Why: Even after `dac5f315e7` removed SQLite's temp B-tree sorter, cold
`worldmachine.Store.loadSnapshot` calls materialized full `[]Object` (`216 B` +
unused `metadata`), duplicated it into `LoadScope`'s `out []Object`, held the
SQLite read tx across `CanonicalID` sorting, and retained `out []Object`
simultaneously with decoded `*worldmachine.Snapshot` maps
([problem record](../problems/wm-six-kind-snapshot-unfiltered-temp-sorter-2026-12-30.md)).

Proof: Precommitment claim `20261230T0522Z-k23-wm-projected-cold-load`
(`status: open`; never settled on author-run output):
- Sequential `GOMAXPROCS=2 -p=1` `go vet` and uncached `-race` suites:
  - `go vet ./internal/objectgraph ./internal/worldmachine ./internal/store`: `PASS`
  - `internal/objectgraph` (`TestReadObjectSnapshot*|TestScopedBackend*|TestHeaderReadsReadNoBody|TestBodyReadsSeekBodiesByRowid|TestSnapshotGapTiming`, incl. `SP1` custody, `SP2` no-`ANALYZE` 256-ID plans, `SP3` >512-row parity, `SP4` WAL checkpoint `busy=1 -> busy=0` tx-closed-before-sort & concurrent write isolation, `SP5` slot & WAL handoff, `SP6` live/tombstone `ErrMissingBody` + redaction + cancel phases, `SP7` fallback & intact `LoadScope`): `PASS` (`80.308s`)
  - `internal/worldmachine` (`TestWMProjected*|TestSnapshotCache*|TestScoreRecovery*|TestEgress*`, incl. `WMP1–WMP5` canonical collisions, malformed-row error order, tombstone/body parity, `MemoryStore` fallback, and `SnapshotCache` singleflight/pending-writes/reset/isolation/parity): `PASS` (`7.991s`)
  - `internal/store` (`TestWALMaintenanceSnapshotGap`): `PASS` (`7.634s`)
- Separated non-race overlay benchmark (`50,000` rows / `30,000` WM / `102.20 MiB` DB, **NO `ANALYZE`**, fresh 1-conn `1.00 MiB` cache per run, `GOMAXPROCS=2 -p=1`, [README](../evidence/k23-wm-projected-cold-load-2026-12-30/README.md)): `PASS` (`22.204s`), exact 8-map SHA-256 parity (`df5c53399e57b8ea...`):
  - **Phase A unsampled medians (`n=10+10` after warmup, zero `ReadMemStats` ticker):** `total` `363ms` -> `279ms` (`-23.3%`), SQLite `tx_hold` `217ms` -> `122ms` (`-43.6%`), `post_tx` `145ms` -> `157ms` (`+8.6%`).
  - **Phase B separate sampled heap medians (`n=4+4`, wall time excluded):** `peak_heap_alloc` `76.19 MiB` -> `48.16 MiB` (`-36.8%`), `peak_heap_inuse` `96.23 MiB` -> `60.16 MiB` (`-37.5%`), `total_alloc` `165.25 MiB` -> `94.78 MiB` (`-42.6%`), `mallocs` `2,131,810` -> `1,290,979` (`-39.4%`), `post_gc_retained` `22.34 MiB` vs `22.34 MiB` (`0.0%` identical).
- Repo gates: `check-entries`, `check-doc-standing`, `check-goal-files`, `check-store-handles`, `check-test-hang-guards.sh`, `check-guest-security-epoch`.

Replaced: Direct `ScopedBackend.LoadScope` call inside `worldmachine.Store.loadSnapshot` (generic `LoadScope` and `ReadObjectSnapshotFiltered` remain intact for all other callers).

## Review follow-up

Projected reads require explicit kinds, including on fallback stores. The
fallback still allocates a projected slice after reading full objects.
Both SQL paths contribute to the existing slot-avoidance test counter.
Projected failure logs identify ReadObjectSnapshotProjected. Their kept
count includes only verified live rows appended to the projection. An
absent body counts as scanned but never kept, even on a tombstone.
Generic reads retain their prior counters. The dispatch test observes
the SQL method during a cold load independently of the shared counter.
The two batch loops remain separate, so future body representation
changes need parity tests on both.

Undo by reverting the follow-up and then the projection commit
`c4315ab153` on the verification lane. The joined reader remains at
`b38e4a328e`. No schema or stored values change.

Local verification on the follow-up reproduced failures in the custody
and timing tests before the fix. Afterward the focused uncached race run
passed in objectgraph (49.568s) and worldmachine (2.038s), including the
dispatch witness. CI and live effect remain unproved.
