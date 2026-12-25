# Texture source-set retirement pins every candidate revision in memory (2026-12-25)

Standing: built | kind: happened | settled-by: live Paper health and RSS after deploy through StartTelemetryRetirement, claim 20261225T1108Z-texture-retire-streams-without-3gib-spike.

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

## Remaining Error

If a single revision body itself exceeds hundreds of megabytes, streaming still
holds that one revision during prepare and stamp. Verification of the live Paper
RSS ceiling after `paper-train-3` plus this fix requires observing
`StartTelemetryRetirement` run after deploy (claim
`20261225T1108Z-texture-retire-streams-without-3gib-spike`).
