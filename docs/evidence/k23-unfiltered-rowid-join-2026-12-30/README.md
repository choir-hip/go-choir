# K23 Disposable Non-Race ABBA Scale Proof: Single-Pass Rowid-Batch Unfiltered Snapshot

Standing: built | kind: happened | settled-by: local Go 1.26.10 non-race ABBA benchmark and -race unit suites on branch t3/k23-unfiltered-rowid-join-dec30 (claim 20261230T0403Z-k23-unfiltered-rowid-join-snapshot)

## Exact Reproduction Command

Run from repository root on a checkout containing this candidate and overlay (Go `1.26.10`, **without** `-race`):

```sh
export GOTOOLCHAIN=go1.26.10 GOFLAGS="-trimpath -gcflags=github.com/yusefmosiah/go-choir/...=-dwarf=false"
OVERLAY=$(mktemp)
trap 'rm -f "$OVERLAY"' EXIT
printf '{"Replace":{"%s/internal/objectgraph/unfiltered_rowid_join_bench_test.go":"%s/docs/evidence/k23-unfiltered-rowid-join-2026-12-30/unfiltered_rowid_join_bench_test.go.overlay"}}' "$PWD" "$PWD" > "$OVERLAY"
go test -count=1 -v -overlay="$OVERLAY" -run '^TestK23UnfilteredRowidJoinBenchDisposable$' ./internal/objectgraph
```

## Fixture & Struct Sizes (Measured)

- **Rows:** `40,000` total (`24,000` WM rows across all 6 kinds with SHA-256 hash suffixes + `16,000` interleaved `choir.event` noise rows, 5% tombstones, ~320 B metadata pad, ~760 B body matching live Paper `759 B` mean).
- **Database file:** `91,004,928 B` (`86.79 MiB`), WAL checkpointed (`TRUNCATE`), SQLite page cache constrained to `PRAGMA cache_size = -1024` (`1.00 MiB`).
- **Go struct sizes (`unsafe.Sizeof`):** `Object = 216 B`, `HeaderRow = 224 B`.
- **Full-output parity:** Byte-for-byte `[]Object` parity verified across `A1 vs B1`, `B2 vs A2`, and public `ReadObjectSnapshotFiltered` (`24,000 / 24,000` rows, `17,892,890 B` = `17.06 MiB` total body bytes).

## Balanced ABBA Non-Race Results (Warm Local OS Cache — NOT Live Paper)

| Run | Path | Total | Phase 1 | Phase 2 | Queries | `TotalAlloc` | `Mallocs` | `LiveRetained` | `NumGC` |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| **A1** | Baseline (`snapshotHeadersSQL(6)` + `attachBodiesWithStats`) | `406ms` | `308ms` | `97ms` | `95` (`1+94`) | `124.54 MiB` (`130,592,208 B`) | `1,225,591` | `36.51 MiB` | `11` |
| **B1** | Candidate (single-pass rowid `LEFT JOIN`) | `312ms` | `41ms` | `271ms` | `100` (`6+94`) | `96.96 MiB` (`101,672,888 B`) | `1,274,462` | `36.50 MiB` | `2` |
| **B2** | Candidate (single-pass rowid `LEFT JOIN`) | `270ms` | `34ms` | `235ms` | `100` (`6+94`) | `96.96 MiB` (`101,673,016 B`) | `1,274,464` | `36.50 MiB` | `6` |
| **A2** | Baseline (`snapshotHeadersSQL(6)` + `attachBodiesWithStats`) | `401ms` | `301ms` | `100ms` | `95` (`1+94`) | `124.53 MiB` (`130,578,672 B`) | `1,225,470` | `36.50 MiB` | `2` |

- **ABBA wall-time mean:** Baseline `404ms` vs Candidate `291ms` (**`-27.8%`**).
- **ABBA `TotalAlloc` mean:** Baseline `124.54 MiB` vs Candidate `96.96 MiB` (**`-22.1%`**, `-27.58 MiB` per call on `24,000` rows).
- **Query count:** `100` (`6 + 94`) vs `95` (`1 + 94`), bounded at `+(K-1)` queries relative to baseline.
- **In-place canonical sort (`24,000` `Object`s):** `2.822ms`.

## Caveats & Non-Claims

1. Local APFS benchmark ran on `302fd7ede0` with warm OS page cache (`1.00 MiB` SQLite cache); **no live Paper latency gain or 90s timeout elimination is claimed until deployed**.
2. Plan selectivity note: on tiny tables where `256` placeholders exceed ~40% of all rows (e.g., `630` rows after `ANALYZE`), SQLite intentionally chooses `SCAN h` over `256` B-tree seeks; on populated tables of `>= 2,000` rows (`2,130` rows + `ANALYZE` pinned in `TestReadObjectSnapshotUnfilteredPlanNoTempSorter/PopulatedAnalyzed`), SQLite plans `SEARCH h USING INTEGER PRIMARY KEY (rowid=?)` + `SEARCH b USING INTEGER PRIMARY KEY (rowid=?) LEFT-JOIN` with zero temp B-tree.
3. Live Paper `04:02Z` (`1,298,039` headers, `791,116` bodies = `600,445,900 B` / `572.63 MiB` in `39.855s`, `~19,850 bodies/sec`) still projects to `~65.4s` for fetching all `1,298,039` bodies alone; shrinking the WM working set remains necessary for comfortable headroom under `90s`.
