# Texture source-set retirement pins every candidate revision in memory (2026-12-25)

Standing: built | kind: happened | settled-by: live Paper health and RSS after deploy through StartTelemetryRetirement, claim 20261225T1715Z-texture-retire-load-rows-under-150mb (1108Z settled false, 1255Z settled false, 1340Z settled true, 1715Z settled true).

Mutation class: red.

## Problem

On 2026-12-25 the live Paper VM (`vm-1669020adcece51c2f5ff9b6df399ef5`, running
`239d46bdd96b`) hit two kernel OOM kills in one boot (`anon-rss` 7,032,048 kB
at boot+89.8 min and 7,156,628 kB at boot+116.6 min) and climbed again to
6.38 GiB RSS (`MemAvailable` 0.32 GiB), triggering `paper:oom_kill` and
`paper:inference_quiet` alerts.

A live heap profile captured at 2026-12-25T11:03Z (5,119.44 MB live Go heap,
6.25 GiB `autoputer` RSS) showed:

- `(*Store).textureSourceSetRetirePlan`: **3,032.46 MB (59.23% of live heap)**
  - `loadTextureSourceSetRetireRevision`: **1,516.70 MB (29.63%)** across 362
    live revision objects (~4.19 MB raw JSON each).
  - `textureSourceSetRetireTargetOf`: **1,515.25 MB (29.60%)** holding the
    unmarshaled `types.Revision` copies of those same 362 revisions.
  - `textureSourceSetRetireLoadRows`: **0.51 MB (0.01%)**.
- Secondary contributor on `239d46bdd96b`: `detectEmergentBeatsIndexed`
  (805.45 MB live, 54.52 GB alloc_space) and `(*Snapshot).clone` (303.13 MB
  live), already fixed in `paper-train-3` (`b21829d33`).

## Cause

`textureSourceSetRetirePlan` (`internal/store/texture_source_set_retire.go`)
loads every candidate revision (up to `perOp * maxOps = 500`) into `states
[]checked`, keeping both `obj.Body` and the unmarshaled `types.Revision` alive
until after `textureSourceSetRetireLoadRows` and every `textureSourceSetRetirePrepare`
call finish. `projectTextureSourceSetRetire` uses the same pattern across up to
50 revisions per apply op (~420 MB on ~4.2 MB revisions).

## Belief & Fix

Resolving candidate targets from `og_objects` headers only (falling back to a
single-revision body read that is immediately discarded only when header
metadata lacks a valid `doc_id` / `revision_id` or is a tombstone/mismatch),
loading `source_ref` rows once for those targets, and then streaming revision
bodies one at a time during `prepare` (and during `stamp` in apply) removes the
`N * revision_size` live heap retention without changing candidate selection,
NULL-key fail-closed behavior, cross-target `byRev` ambiguity handling, SQL
index plans, or replay results.

## Follow-up evidence: `90b9c5e94a79` boot+40m (2026-12-25T12:49:47Z)

`90b9c5e94a79` eliminated the `3.03 GiB` `obj.Body` / `types.Revision`
retention: live Paper had 0 kernel OOM kills and `LIVE PAPER HEALTH: OK` at
boot+40m. However `hwm_kib` still spiked 3.94 -> 5.17 GiB (`rss` 3.81 GiB),
and `boot40-heap.pb.gz` (2,271.95 MB live `inuse_space`) showed **1,053.46 MB
(46.4%)** retained across pending revisions:

- `textureSourceSetRetirePrepare` (`prep.expectedEntities`): **956.07 MB
  (42.08%)**, through `textureTurnProjectSourceSet` 744.17 MB ->
  `normalizeTextureSourceEntityGraphRecord` 592.15 MB ->
  `TextureSourceGraphVersionID` 672.66 MB cum ->
  `objectgraph.NormalizeMetadata` / `encoding/json.Marshal` 592.15 MB +
  `lifecycleSourceGraphCanonicalID` 74.51 MB.
- `textureSourceSetRetireLoadEntities`: **97.39 MB (4.29%)** (71.36 MB
  flat, 21.02 MB `Unmarshal`).

`textureSourceSetRetireLoadRows` also allocated 9,504.41 MB in the window,
against 3,036.41 MB for streamed `loadTextureSourceSetRetireRevision` and
1 MB for `resolveTextureSourceSetRetireTargets`.

## Follow-up wedge: `90b9c5e94a79` boot+59m (2026-12-25T13:09:01Z)

At `2026-12-25T13:09:01Z` Paper (`90b9c5e94a79`, 0 OOM kills, RSS 2.37 GiB)
entered `status=degraded` / `projection_repair_required` (`local_seq=18788872`,
`platform_seq=18788873`, `consecutive=300+`, `running_runs=0`):

`finalize recovery: computer event projection: poison event cannot wedge the computer: computer event projection: op 0: texture source set retire: query refs: context deadline exceeded`

`recoverPreparedInPlaceLocked` (`internal/computerevent/appender.go:1330`)
ran `RecoverPrepared` under a hardcoded `1 * time.Minute` timeout (versus
`finalizeTimeout = 5 * time.Minute`), so a `projectTextureSourceSetRetire`
`query refs` across `textureSourceSetRetireDocumentsPerOp = 5` documents timed
out at 60 s while `vmctl` reclaimed 1.4-2.0 GB/min cache, got classified as
`ErrProjectionPoison`, and `recoveryFailedAt` enforced a 30 s cooldown before
subsequent appends attempted in-place recovery again, hitting the 60 s timeout
repeatedly on subsequent appends. A deploy refresh clears the wedged row at seq
`18788873` via boot `runReplayPhase` / `Reconstruct` under the 30 m
`bootstrapBudget` (which discards prepared rows and refuses
`recoverPreparedInPlaceLocked` at `internal/computerevent/appender.go:1322`),
tracked in claim `20261225T1340Z-paper-seq-18788873-clears-on-boot-replay`.
Separately, raising `inPlaceRecoveryTimeout = finalizeTimeout` (5 m) protects
running computers against future 60 s `ErrProjectionPoison` loops (requiring an
actual in-place recovery observation or controlled `d@e` drill for live proof);
setting `textureSourceSetRetireDocumentsPerOp = 1` (keeping
`textureSourceSetRetireDocumentsPerPass = 50` so the pass scan window and
1,000-document-key barren-pass upper bound stay unchanged) prevents future
retire ops from bundling 5 documents together, and short-circuiting attempt 0
on `mismatch` avoids wasted work before reload.

## Follow-up evidence: `81875c352` boot+57m (2026-12-25T16:57Z)

`81875c352` cleared seq `18788873` via boot replay (`16:00:19Z -> 16:03:20Z`,
`~3m01s`, `event_head_sequence=18788895`, claim `20261225T1340Z` settled
`true`, Brier `0.01`) and cut `Prepare + LoadEntities` `70.5x`
(`1,053.46 MB -> 14.94 MB`: `textureSourceSetRetirePrepare` `3.00 MB` live /
`13.05 GB` alloc + `textureSourceSetRetireLoadEntities` `11.93 MB` live /
`1.00 GB` alloc, with the live goroutine inside
`textureSourceSetRetireLoadEntities` at line `799`).

However, `autoputer` RSS was `3.86 GiB` and HWM briefly hit `4.69 GiB`
(`4,916,180 KiB`; `0` OOM kills, `LIVE PAPER HEALTH: OK`; one transient 12s
`check idempotency: context deadline exceeded` wedge at `16:54:29Z` cleared at
`16:54:41Z`), so claim `20261225T1255Z` settled `false` (Brier `0.64`) on its
conjunctive `RSS < 3.0 GiB` clause. `boot55-heap.pb.gz` exposed the next
dominant live holder:

- `textureSourceSetRetireLoadRows.func2`: **`2,172.62 MB` (`71.69%` of
  `3,030.54 MB` total live heap)** and **`12,264,944` heap objects (`75.29%` of
  all live Go objects)** across `725,851` `source_ref` rows retained
  simultaneously (`718.70 MB` `rec.Metadata`, `587.55 MB` decoded strings,
  `487.33 MB` outer `Metadata`, `275.53 MB` slices). All non-retirement live
  heap in `autoputer` was only `842 MB`.

## Remaining Error

Wave P4a (`texture-retire-stream-rows`) replaces `textureRetireRefRow` with a
zero-pointer summary struct backed by an append-only `idArena []byte`, a
length-prefixed SHA-256 `fieldsDigest` over the 15 non-timestamp fields, Unix
seconds/nanoseconds, per-load interned `runID`/`entityID` tables, and an O(1)
primary-key reload (`textureSourceSetRetireRefByIDSQL`) only on mismatch, and
streams validated planner targets per connected `(DocID, RevisionID)` component
after one global NULL-key probe. Local proof (`TestTextureSourceSetRetireLoadRowsBoundedMemory`,
2,400 `source_ref` rows with `~1 KiB` `runID`) dropped peak live heap from
`8.96 -> 0.11 MiB` (multi-doc planner), `7.98 -> 0.68 MiB` (single-doc
planner), and `9.03 -> 0.73 MiB` (single-doc apply). Live proof is tracked in
`20261225T1715Z-texture-retire-load-rows-under-150mb`.

If a single document itself holds millions of `source_ref` rows, even compact
summaries (`96 B` + `idArena`) scale linearly with that single document's row
count; if a single revision body itself exceeds hundreds of megabytes,
streaming still holds that one revision during prepare and stamp.

### Wave P4a live proof (2026-12-26T05:05Z, `9c0afd2a4634`)

Captured mid-drain at `boot+68m` (`2026-12-26T05:05:24Z`,
`boot68-9c0afd2a4-pass3-heap.pb.gz`) while goroutine `307605` was actively
inside `(*Store).retireTextureSourceSetsPass`
(`texture_source_set_retire.go:2467`) removing ref rows (`05:05:21Z..05:05:24Z`)
after draining `41,314+` ref rows across `113+` ops / `428+` revisions earlier
in the boot (`04:11:18Z..04:38:16Z`):

- `alloc_space` (`101,222.75 MB` total): `textureSourceSetRetireLoadRows`
  `1,558.00 MB` cum / `126.34 MB` flat; `textureSourceSetRetirePrepare`
  `8,169.30 MB` cum / `112.36 MB` flat; `textureSourceSetRetireLoadEntities`
  `641.63 MB` cum / `127.51 MB` flat.
- `inuse_space`: `0.00 MB` (`no matches found`) for
  `textureSourceSetRetireLoadRows`, `textureSourceSetRetirePrepare`, and
  `textureSourceSetRetireLoadEntities` (down from `2,172.62 MB` / `12.26M`
  objects on `81875c352` at `boot+57m`).
- Memory & health: active `autoputer` RSS `2.38 GiB` (`procmem 2,496,264 KiB`)
  / `2.39 GiB` (`scripts/check-live-paper-health`), `MemAvailable 4.81 GiB`,
  boot peak `hwm_kib` flat at `3,265,736 KiB` (`3.11 GiB`, down `1.58 GiB` from
  `4.69 GiB`), `0` kernel OOM kills, `disk 80.8%`, `newest story 2.3 min`,
  `302` routing progress lines / `57` intake polls, `0` open alerts
  (`LIVE PAPER HEALTH: OK`).
- Claim `20261225T1715Z-texture-retire-load-rows-under-150mb` (`p: 0.75`)
  settled `true` (Brier `0.0625`).
