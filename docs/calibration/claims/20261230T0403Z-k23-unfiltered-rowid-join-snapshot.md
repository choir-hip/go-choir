---
id: 20261230T0403Z-k23-unfiltered-rowid-join-snapshot
recorded: 2026-12-30T04:03Z
who: agent
kind: experiment
p: 0.75
settle_by: 2026-12-31T04:03Z
evidence_source: local RED/GREEN plan proof, permanent >512-row -race tests, disposable balanced-order non-race scale benchmark (wall time, TotalAlloc, HeapAlloc/HeapInuse, query count), and repo gates on branch from a485b0fd71
status: open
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

Retraction note (2026-12-30T04:52Z): The premature `outcome: true` settlement
recorded in `302fd7ede0` was retracted while preserving the original prediction
and probability (`p: 0.75`) verbatim. Local tests and local non-race benchmarks
are author-run checks; this claim remains `status: open` until independent lane
CI runs on the final commit and any live/staging acceptance evidence is weighed
without transferring baseline body-only rates to the joined query.
