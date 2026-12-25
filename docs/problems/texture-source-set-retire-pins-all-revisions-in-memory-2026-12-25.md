# Texture source-set retirement pins every candidate revision in memory (2026-12-25)

Standing: built | kind: happened | settled-by: live Paper health and RSS after deploy through StartTelemetryRetirement, claims 20261225T1255Z-texture-retire-streams-entities-under-100mb and 20261225T1340Z-paper-seq-18788873-clears-on-boot-replay (1108Z settled false).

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

## Remaining Error

The entity retention is the fix's next layer: `textureSourceSetRetirePrepare`
returned `prep.expectedEntities` maps for every pending revision and
`textureSourceSetRetireLoadEntities` loaded every pending revision's rows in
one batch. Verifying each revision's entities immediately inside the streaming
loop and keeping only `{canonicalID, runID, refIDs}` or `{entry, docKey}`
removes that retention; live Paper proof is tracked by claim
`20261225T1255Z-texture-retire-streams-entities-under-100mb`.

The remaining error after that is the `source_ref` rows themselves:
`textureSourceSetRetireLoadRows` still loads every surviving `source_ref` row
for a batch at once (9,504.41 MB allocated in the window), though each
target's rows are freed as its revisions finish. If a single revision body
itself exceeds hundreds of megabytes, streaming still holds that one revision
during prepare and stamp.
