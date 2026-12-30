# K23 Separated Unsampled Timing & Sampled Heap Evidence: Production WM Projected Cold Load

Standing: built | kind: happened | settled-by: local Go 1.26.10 non-race separated unsampled timing (n=10+10) and sampled heap (n=4+4) overlay runs on production ReadObjectSnapshotProjected / LoadScopeProjected; claim 20261230T0522Z-k23-wm-projected-cold-load remains open awaiting independent review and lane CI

The measured projection and overlay are in `4e8cc5be16be76c397763b5c61ece49f157b837a`.
The rebased `c4315ab153` has identical internal, command and benchmark files.
The parent `dac5f315e7` lacks the projection. Both arms ran in the candidate
tree using different read methods. No benchmark result here measures later
changes to failure reporting.

## Exact Reproduction Command

Run from repository root (`GOMAXPROCS=2 -p=1`, Go `1.26.10`, **without** `-race`):

```sh
export GOTOOLCHAIN=go1.26.10 GOFLAGS="-trimpath -gcflags=github.com/yusefmosiah/go-choir/...=-dwarf=false"
OVERLAY=$(mktemp)
trap 'rm -f "$OVERLAY"' EXIT
printf '{"Replace":{"%s/internal/worldmachine/wm_projected_bench_test.go":"%s/docs/evidence/k23-wm-projected-cold-load-2026-12-30/wm_projected_bench_test.go.overlay"}}' "$PWD" "$PWD" > "$OVERLAY"
GOMAXPROCS=2 go test -p=1 -count=1 -v -overlay="$OVERLAY" -run '^TestK23WMProjectedBenchDisposable$' ./internal/worldmachine
```

## Fixture & Experimental Controls

- **Compared production paths:**
  - **Baseline (`baseline_LoadScope`):** Generic `ScopedBackend.LoadScope` -> `SQLStore.ReadObjectSnapshotFiltered` -> `decodeSnapshotObject` loop over all 6 `choir.wm_*` kinds.
  - **Candidate (`candidate_LoadScopeProjected`):** Production `worldmachine.Store.loadSnapshot` -> `ScopedBackend.LoadScopeProjected` -> `SQLStore.ReadObjectSnapshotProjected` (single `ReadOnly` tx closed before canonical sort, 5 projected header cols + body, tombstone body-presence check preserved) -> incremental `rows[i] = objectgraph.ProjectedScopeObject{}` release during decode.
- **Database:** `50,000` rows (`30,000` real 6-kind WM rows incl. `5%` tombstones -> `28,500` live map entries, `16,360,800 B` = `15.60 MiB` WM bodies, `545 B` mean + `20,000` interleaved `choir.event` noise rows), `107,163,648 B` (`102.20 MiB`), **NO `ANALYZE`** (`sqlite_stat1 == 0`), WAL `TRUNCATE`.
- **Fresh connection & cache control per run:** Every individual run opens and closes a fresh single-connection SQLite read pool (`SetMaxOpenConns(1)`, `PRAGMA cache_size = -1024` = `1.00 MiB`), wrapped in a driver probe verifying `txCount == 1` and measuring exact `BeginTx -> Commit` `tx_hold` and `queries` (`124` on both paths).
- **Struct sizes (`unsafe.Sizeof`):** `objectgraph.Object = 216 B`, `objectgraph.ProjectedScopeObject = 72 B` (`-66.7%`).
- **Decoded 8-map parity:** Identical deterministic SHA-256 (`df5c53399e57b8ea...`) across all 30 runs (2 warmup + 20 Phase A + 8 Phase B).

## Phase A: Unsampled Interleaved Timing (ZERO `ReadMemStats` Ticker)

Warmup (discarded): `baseline=(total=453ms tx_hold=276ms post_tx=177ms q=124)`, `candidate=(total=343ms tx_hold=162ms post_tx=181ms q=124)`.

### Raw Sanitized Runs (5 ABBA Blocks: `n=10` Baseline, `n=10` Candidate)

| Block.Step | Path | `total` | `tx_hold` | `post_tx` | Queries |
| --- | --- | ---: | ---: | ---: | ---: |
| `B1.A1` | `baseline_LoadScope` | `354ms` | `217ms` | `136ms` | `124` |
| `B1.B1` | `candidate_LoadScopeProjected` | `268ms` | `117ms` | `151ms` | `124` |
| `B1.B2` | `candidate_LoadScopeProjected` | `277ms` | `120ms` | `157ms` | `124` |
| `B1.A2` | `baseline_LoadScope` | `377ms` | `234ms` | `143ms` | `124` |
| `B2.A1` | `baseline_LoadScope` | `340ms` | `206ms` | `134ms` | `124` |
| `B2.B1` | `candidate_LoadScopeProjected` | `277ms` | `120ms` | `157ms` | `124` |
| `B2.B2` | `candidate_LoadScopeProjected` | `273ms` | `117ms` | `155ms` | `124` |
| `B2.A2` | `baseline_LoadScope` | `363ms` | `216ms` | `147ms` | `124` |
| `B3.A1` | `baseline_LoadScope` | `434ms` | `259ms` | `175ms` | `124` |
| `B3.B1` | `candidate_LoadScopeProjected` | `352ms` | `170ms` | `183ms` | `124` |
| `B3.B2` | `candidate_LoadScopeProjected` | `357ms` | `157ms` | `200ms` | `124` |
| `B3.A2` | `baseline_LoadScope` | `436ms` | `286ms` | `150ms` | `124` |
| `B4.A1` | `baseline_LoadScope` | `364ms` | `214ms` | `150ms` | `124` |
| `B4.B1` | `candidate_LoadScopeProjected` | `280ms` | `126ms` | `154ms` | `124` |
| `B4.B2` | `candidate_LoadScopeProjected` | `284ms` | `126ms` | `159ms` | `124` |
| `B4.A2` | `baseline_LoadScope` | `347ms` | `211ms` | `136ms` | `124` |
| `B5.A1` | `baseline_LoadScope` | `364ms` | `216ms` | `147ms` | `124` |
| `B5.B1` | `candidate_LoadScopeProjected` | `269ms` | `115ms` | `154ms` | `124` |
| `B5.B2` | `candidate_LoadScopeProjected` | `283ms` | `124ms` | `158ms` | `124` |
| `B5.A2` | `baseline_LoadScope` | `358ms` | `218ms` | `140ms` | `124` |

### Phase A Medians (`n=10` Each)

| Metric | Baseline Median (IQR / Range) | Candidate Median (IQR / Range) | Median Delta |
| --- | --- | --- | ---: |
| End-to-end `total` | **`363ms`** (`354..377ms` / `340..436ms`) | **`279ms`** (`273..284ms` / `268..357ms`) | **`-23.3%`** |
| SQLite `tx_hold` | **`217ms`** (`214..234ms` / `206..286ms`) | **`122ms`** (`117..126ms` / `115..170ms`) | **`-43.6%`** |
| `post_tx` (`sort`+`decode` / `LoadScope`+`decode`) | **`145ms`** (`136..150ms` / `134..175ms`) | **`157ms`** (`154..159ms` / `151..200ms`) | **`+8.6%`** |

## Phase B: Separate Sampled Heap (`1ms` `ReadMemStats`; Wall Time Excluded)

### Raw Sanitized Runs (2 ABBA Blocks: `n=4` Baseline, `n=4` Candidate)

| Block.Step | Path | Base (`Alloc`/`Inuse`) | `peak_heap_alloc` | `peak_heap_inuse` | `total_alloc` | `mallocs` | `post_gc_retained` | `NumGC` |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| `H1.A1` | `baseline_LoadScope` | `2.28 / 4.29 MiB` | `76.75 MiB` | `94.59 MiB` | `165.25 MiB` (`173,272,512 B`) | `2,131,808` | `22.34 MiB` | `8` |
| `H1.B1` | `candidate_LoadScopeProjected` | `2.28 / 4.29 MiB` | `48.33 MiB` | `59.43 MiB` | `94.78 MiB` (`99,381,424 B`) | `1,290,987` | `22.34 MiB` | `8` |
| `H1.B2` | `candidate_LoadScopeProjected` | `2.28 / 4.29 MiB` | `48.32 MiB` | `62.21 MiB` | `94.78 MiB` (`99,380,344 B`) | `1,290,979` | `22.34 MiB` | `8` |
| `H1.A2` | `baseline_LoadScope` | `2.28 / 4.29 MiB` | `76.38 MiB` | `95.30 MiB` | `165.25 MiB` (`173,274,352 B`) | `2,131,826` | `22.35 MiB` | `8` |
| `H2.A1` | `baseline_LoadScope` | `2.28 / 4.29 MiB` | `75.98 MiB` | `97.60 MiB` | `165.25 MiB` (`173,272,984 B`) | `2,131,813` | `22.34 MiB` | `8` |
| `H2.B1` | `candidate_LoadScopeProjected` | `2.28 / 4.29 MiB` | `47.99 MiB` | `58.48 MiB` | `94.78 MiB` (`99,380,032 B`) | `1,290,977` | `22.34 MiB` | `8` |
| `H2.B2` | `candidate_LoadScopeProjected` | `2.28 / 4.29 MiB` | `47.19 MiB` | `60.88 MiB` | `94.78 MiB` (`99,380,456 B`) | `1,290,979` | `22.34 MiB` | `8` |
| `H2.A2` | `baseline_LoadScope` | `2.28 / 4.29 MiB` | `76.00 MiB` | `97.16 MiB` | `165.25 MiB` (`173,272,456 B`) | `2,131,807` | `22.34 MiB` | `8` |

### Phase B Medians (`n=4` Each)

| Metric | Baseline Median | Candidate Median | Median Delta |
| --- | ---: | ---: | ---: |
| In-flight `peak_heap_alloc` | `76.19 MiB` | `48.16 MiB` | **`-36.8%`** |
| In-flight `peak_heap_inuse` | `96.23 MiB` | `60.16 MiB` | **`-37.5%`** |
| Cumulative `total_alloc` | `165.25 MiB` | `94.78 MiB` | **`-42.6%`** |
| `mallocs` | `2,131,810` | `1,290,979` | **`-39.4%`** |
| `post_gc_retained` (`*Snapshot`) | `22.34 MiB` | `22.34 MiB` | **`0.0%` (identical)** |

## Non-Claims & Limits

1. **No performance extrapolation to live Paper:** This local Mac APFS fixture (`30k` WM rows / `102.20 MiB` DB) operates with warm OS page cache despite fresh per-run `1.00 MiB` SQLite page caches. Live Paper (`1.30M` WM rows / `~90 GiB` DB) has different storage I/O and memory conditions; no live timeout elimination or live guest RSS reduction is claimed until deployed and observed.
2. **Steady-state retained heap is identical (`22.34 MiB`):** Durable working-set and disk reduction still requires live per-kind attribution (`?store_composition=start`) before choosing what to split or retire.
3. **Precommitment claim stays open:** `20261230T0522Z-k23-wm-projected-cold-load` is not settled on author-run output; independent two-seat review and lane CI are required.
