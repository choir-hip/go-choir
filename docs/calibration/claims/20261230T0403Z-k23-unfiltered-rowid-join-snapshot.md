---
id: 20261230T0403Z-k23-unfiltered-rowid-join-snapshot
recorded: 2026-12-30T04:03Z
who: agent
kind: experiment
p: 0.75
settle_by: 2026-12-31T04:03Z
evidence_source: local RED/GREEN plan proof, permanent >512-row -race tests, disposable balanced-order non-race scale benchmark (wall time, TotalAlloc, HeapAlloc/HeapInuse, query count), and repo gates on branch from a485b0fd71
status: settled
settled: 2026-12-30T04:12Z
outcome: true
evidence: RED proof on unmodified a485b0fd71 failed SU1 showing USE TEMP B-TREE FOR ORDER BY; GREEN plans COVERING INDEX idx_og_objects_kind_owner_computer + INTEGER PRIMARY KEY (rowid=?) LEFT-JOIN; permanent >512-row -race suites passed (objectgraph 53.697s incl concurrent INSERT/UPDATE/DELETE after ID selection + SQL NULL/X''/tombstone/ErrMissingBody, worldmachine TestSnapshotCache 9.481s, store TestWALMaintenanceSnapshotGap 10.730s, go vet clean); disposable non-race ABBA 40,000-row (86.79 MiB DB, 1.00 MiB SQLite cache) benchmark passed with exact 24,000-object parity: baseline_avg=404ms vs candidate_avg=291ms (-27.8%), TotalAlloc 124.54 MiB vs 96.96 MiB (-22.1%), queries 95 vs 100 (+5), sizeof(Object)=216B vs sizeof(HeaderRow)=224B; no live Paper gain claimed
brier: 0.0625
---

Restricting the ReadObjectSnapshotFiltered Phase 1/2 change strictly to
len(kinds) > 0 && keep == nil using a covering-index obj_id scan plus a single
ascending 256-rowid LEFT JOIN og_bodies pass into one []Object slice (zero
schema/filtered-window/boot-gate/timeout changes) will:

1. Fail RED on unmodified a485b0fd71 for the 6-kind Phase 1 no-temp-sorter plan
   test, then pass GREEN with COVERING INDEX idx_og_objects_kind_owner_computer
   and INTEGER PRIMARY KEY (rowid=?) plans (zero USE TEMP B-TREE FOR ORDER BY)
   and K + ceil(N/256) queries (+5 vs baseline's 1 + ceil(N/256) for 6 kinds).
2. Pass permanent >512-row scrambled-hash -race tests covering exact canonical
   order, duplicate/unsorted kinds, SQL NULL vs empty bodies, ErrMissingBody on
   missing og_bodies row, tombstones, concurrent writes after ID selection, and
   existing ST1-ST7 timing/error semantics.
3. On a disposable balanced-order (ABBA) non-race realistic scale benchmark with
   exact full-output parity, show lower retained allocation/memory overhead
   (single []Object array vs kept []HeaderRow + out []Object + order []lookup)
   and measurable or clearly bounded wall-time comparison (or honestly recommend
   holding if wall time is inconclusive).
