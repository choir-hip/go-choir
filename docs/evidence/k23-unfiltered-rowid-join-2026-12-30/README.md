# K23 Disposable Non-Race ABBA Scale Proof: Single-Pass Rowid-Batch Unfiltered Snapshot

Standing: built | kind: happened | settled-by: local Go 1.26.10 non-race ABBA benchmark on final runtime code 03d426dda03c001aeb8d12c3db4af2ab7266e956; independent lane CI and deployed proof still required (claim 20261230T0403Z-k23-unfiltered-rowid-join-snapshot remains open)

## Exact Reproduction Command

Use the repository root at `7a7f0c8070c2aba04f6579721eb0d670bd102e40` for the original 100,000-row overlay and Go 1.26.10 without the race detector. The runtime at `03d426dda0` is identical but that checkout contains the older, smaller overlay. The original cache setting applied to one pooled connection. The revised recipe pins the pool to one connection for repeatability. The published measurements predate that change.

```sh
export GOTOOLCHAIN=go1.26.10 GOFLAGS="-trimpath -gcflags=github.com/yusefmosiah/go-choir/...=-dwarf=false"
OVERLAY=$(mktemp)
trap 'rm -f "$OVERLAY"' EXIT
printf '{"Replace":{"%s/internal/objectgraph/unfiltered_rowid_join_bench_test.go":"%s/docs/evidence/k23-unfiltered-rowid-join-2026-12-30/unfiltered_rowid_join_bench_test.go.overlay"}}' "$PWD" "$PWD" > "$OVERLAY"
go test -count=1 -v -overlay="$OVERLAY" -run '^TestK23UnfilteredRowidJoinBenchDisposable$' ./internal/objectgraph
```

## Fixture & Measurement Hygiene (`03d426dda0`)

- **Rows:** `100,000` total (`60,000` WM rows across all 6 `choir.wm_*` kinds with SHA-256 hash suffixes + `40,000` interleaved `choir.event` noise rows, 5% tombstones among WM rows, ~320 B metadata pad, ~760 B body matching live Paper `759 B` mean).
- **Database file:** `232,873,984 B` (`222.09 MiB`), `ANALYZE` run, WAL checkpointed (`TRUNCATE`), SQLite page cache constrained to `PRAGMA cache_size = -2048` (`2.00 MiB` << `222.09 MiB` DB).
- **Go struct sizes (`unsafe.Sizeof`):** `Object = 216 B`, `HeaderRow = 224 B`.
- **Symmetric starting heap & peak sampling:** Before each run (`A1`, `B1`, `B2`, `A2`), the previous run's `[]Object` slice is released after hashing the fixture fields except SupersededBy, and `runtime.GC(); debug.FreeOSMemory(); runtime.GC()` resets every run to an identical `~2.46 MiB` `HeapAlloc` / `~4.10 MiB` `HeapInuse` baseline (preventing prior-run retention from distorting `GOGC=100` pacing). A `1ms` background `runtime.ReadMemStats` sampler plus phase-boundary probes records absolute in-flight `peak_heap_alloc` and `peak_heap_inuse` separately from cumulative `total_alloc`, `mallocs`, and `post_gc_retained`. Note that `1ms` `ReadMemStats` sampling introduces symmetric STW overhead to both paths (`877–1,460` samples/run).
- **Full-output parity:** Exact byte-for-byte SHA-256 parity (`17ceb68249ee5154...`) verified across the hashed fields (excluding the empty SupersededBy) of all `60,000` returned `Object`s (`44,748,890 B` = `42.68 MiB` body bytes) for `A1 == B1 == B2 == A2 == public ReadObjectSnapshotFiltered`.

## Balanced ABBA Non-Race Results on `03d426dda0` (Warm Local OS Cache — NOT Live Paper)

Baseline and candidate phases do **different work** and are listed separately:

- **Baseline (`baseline_two_phase`):** `p1_headers` (`snapshotHeadersSQL(6)` — scans `og_objects` + `USE TEMP B-TREE FOR ORDER BY`), then `p2_bodies_only` (`attachBodiesWithStats` — `235` `og_bodies`-only rowid batches). Total queries: `236` (`1 + 235`).
- **Candidate (`candidate_joined_pass`):** `step1_obj_ids` (`6` covering-index `obj_id` scans + `slices.Sort`), then `step2_joined_batches` (`235` rowid batches executing `og_objects LEFT JOIN og_bodies`), then `step3_canon_sort` (in-place `CanonicalID` sort). Total queries: `241` (`6 + 235`).

### Elapsed & Phase Breakdown

| Run | Path | Full Elapsed | Baseline `p1_headers` | Baseline `p2_bodies_only` | Cand `step1_obj_ids` | Cand `step2_joined_batches` | Cand `step3_canon_sort` | Queries |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| **A1** | `baseline_two_phase` | `2.754s` | `2.337s` | `416ms` | — | — | — | `236` (`1+235`) |
| **B1** | `candidate_joined_pass` | `2.091s` | — | — | `102ms` | `1.842s` | `144ms` | `241` (`6+235`) |
| **B2** | `candidate_joined_pass` | `1.363s` | — | — | `143ms` | `1.111s` | `106ms` | `241` (`6+235`) |
| **A2** | `baseline_two_phase` | `1.887s` | `1.548s` | `339ms` | — | — | — | `236` (`1+235`) |
| **Mean A** | `baseline_two_phase` | **`2.321s`** | `1.943s` | `378ms` | — | — | — | `236` |
| **Mean B** | `candidate_joined_pass` | **`1.727s` (`-25.6%`)** | — | — | `123ms` | `1.477s` | `125ms` | `241` (`+5`) |

### In-Flight Peak Memory vs Cumulative Allocation vs Post-GC Retained Heap

| Run | Path | Base Heap (`Alloc`/`Inuse`) | In-Flight `peak_heap_alloc` | In-Flight `peak_heap_inuse` | Cumulative `total_alloc` | `mallocs` | `post_gc_retained` | `NumGC` |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| **A1** | `baseline_two_phase` | `2.45 / 4.08 MiB` | `135.92 MiB` | `154.02 MiB` | `314.60 MiB` (`329,886,864 B`) | `3,064,349` | `91.42 MiB` | `15` |
| **B1** | `candidate_joined_pass` | `2.46 / 4.11 MiB` | `141.24 MiB` | `149.34 MiB` | `254.91 MiB` (`267,293,992 B`) | `3,186,843` | `91.41 MiB` | `9` |
| **B2** | `candidate_joined_pass` | `2.46 / 4.10 MiB` | `126.78 MiB` | `134.13 MiB` | `254.91 MiB` (`267,291,352 B`) | `3,186,823` | `91.41 MiB` | `9` |
| **A2** | `baseline_two_phase` | `2.46 / 4.10 MiB` | `143.19 MiB` | `159.02 MiB` | `314.60 MiB` (`329,881,376 B`) | `3,064,300` | `91.40 MiB` | `16` |
| **Mean A** | `baseline_two_phase` | `2.46 / 4.09 MiB` | **`139.55 MiB`** | **`156.52 MiB`** | **`314.60 MiB`** | **`3,064,324`** | **`91.41 MiB`** | `15.5` |
| **Mean B** | `candidate_joined_pass` | `2.46 / 4.11 MiB` | **`134.01 MiB` (`-4.0%`)** | **`141.74 MiB` (`-9.4%`)** | **`254.91 MiB` (`-19.0%`)** | **`3,186,833` (`+4.0%`)** | **`91.41 MiB` (`0.0%`)** | `9.0` |

### Key Takeaways (Honest Accounting)

1. **Full elapsed:** Candidate reduced full elapsed by **`-25.6%`** (`2.321s` -> `1.727s`) on this warm-OS-cache local fixture, eliminating baseline's `p1_headers` temp-sorter stall (`1.943s` -> `123ms` `step1_obj_ids` + `125ms` `step3_canon_sort`).
2. **Joined pass is materially slower than baseline's body-only phase:** Candidate `step2_joined_batches` averaged `1.477s` vs baseline `p2_bodies_only` `378ms` (**`3.9x` slower per rowid batch**), because Step 2 reads **both** `og_objects` and `og_bodies` per batch instead of `og_bodies` alone. Therefore, **baseline's live `04:02Z` body-only rate (`~19,850 bodies/sec`) MUST NOT be transferred to predict candidate Step 2 throughput on live Paper**.
3. **In-flight peak memory vs allocation churn vs retained heap:**
   - **Cumulative `total_alloc`:** `-19.0%` (`314.60 MiB` -> `254.91 MiB`, `-59.69 MiB` less GC churn on `60,000` rows; `9` GCs vs `15–16` GCs).
   - **In-flight `peak_heap_inuse`:** `-9.4%` (`156.52 MiB` -> `141.74 MiB`, lower on both pairs).
   - **In-flight `peak_heap_alloc`:** `-4.0%` mean (`139.55 MiB` -> `134.01 MiB`), noisy under `GOGC=100` (with `B1` `141.24 MiB` slightly above `A1` `135.92 MiB`).
   - **`post_gc_retained` heap is IDENTICAL (`91.41 MiB` vs `91.41 MiB`):** Both paths return the exact same `60,000`-element `[]Object` slice; steady-state retained memory after return does not decrease.
   - **`mallocs` count is HIGHER on candidate (`+4.0%`, `3,186,833` vs `3,064,324`, `+2.04` mallocs/row):** Scanning 13 columns via `scanObjectRow` across `235` joined batches allocates more small objects than baseline's single header query + 2-column body batches even while allocating `59.69 MiB` fewer total bytes.

## Caveats & Non-Claims

1. Local APFS benchmark ran on `03d426dda0` with warm OS page cache (`2.00 MiB` SQLite cache, `100,000` rows / `222.09 MiB` DB — `~21.6x` smaller than live Paper's `1,298,039` WM rows and `~90 GiB` DB). **No live Paper latency gain, 90s timeout elimination, or live guest RSS reduction is claimed until deployed and measured.**
2. Independent lane CI has not yet run on this branch; claim `20261230T0403Z-k23-unfiltered-rowid-join-snapshot` remains `status: open`.
3. Plan selectivity note: on tiny tables where `256` placeholders exceed ~40% of all rows (e.g., `630` rows after `ANALYZE`), SQLite intentionally chooses `SCAN h` over `256` B-tree seeks; on populated tables of `>= 2,000` rows (`2,130` rows + `ANALYZE` pinned in `TestReadObjectSnapshotUnfilteredPlanNoTempSorter/PopulatedAnalyzed`), SQLite plans `SEARCH h USING INTEGER PRIMARY KEY (rowid=?)` + `SEARCH b USING INTEGER PRIMARY KEY (rowid=?) LEFT-JOIN` with zero temp B-tree.

## Durable Working-Set Reduction Options (Caller-Needs Summary)

Because `post_gc_retained` is identical and `1.30M` full objects remain a large payload regardless of SQLite query plan, durable relief requires reducing what callers materialize. Grounded in the two production kind-scoped unfiltered callers (`internal/objectgraph/wm_backend.go` `ScopedBackend.LoadScope` -> `internal/worldmachine/store.go` `Store.loadSnapshot`, and `internal/store/lifecycle.go` `ListLifecycleTrajectoriesByOwner`):

1. **Stream-decode WM batches directly into `*worldmachine.Snapshot` maps:** Avoids retaining `[]objectgraph.Object` simultaneously with decoded maps (`Store.loadSnapshot` discards tombstones, ignores `obj.Metadata`, and stores results in unordered maps).
2. **Filter `h.tombstone = 0` before `og_bodies` lookup:** Both `ScopedBackend.LoadScope` and `Store.loadSnapshot` drop tombstones immediately after decoding; measure live tombstone share before relying on this for sizing.
3. **Measure per-kind `choir.wm_*` row/byte counts and split cold vs hot kinds:** Move monotonically growing historical/audit kinds (`KindBacking`, `KindCitation`, settled `KindEvent`/`KindSettlement`) off the monolithic eager snapshot load to indexed/on-demand queries or bounded active-horizon projections.
4. **In-place tombstone application in `worldmachine.SnapshotCache.ApplyObjects`:** Prevents any single tombstoned write from triggering `c.Invalidate(scope)` and forcing a full `1.30M`-row reload.
5. **Indexed `ORDER BY updated_at DESC LIMIT ?` for `ListLifecycleTrajectoriesByOwner`:** Avoids loading all historical `choir.trajectory` rows before Go-side sort and truncation.
