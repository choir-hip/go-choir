---
date: 2026-12-25
title: Texture source-set retirement streams revisions one at a time
class: red
---
What: `textureSourceSetRetirePlan` and `projectTextureSourceSetRetire` in `internal/store/texture_source_set_retire.go` now resolve provisional candidate targets from `og_objects` headers (with a one-at-a-time body fallback when header metadata lacks a valid `doc_id`/`revision_id`), load `choir.source_ref` rows once for those targets, and then load, verify, and drop each revision body one at a time (if any revision's body target disagrees with its header or a header-valid revision proves unusable, reloading `choir.source_ref` rows once for the exact body-validated target set in a second streaming attempt, and reloading one verified revision at a time to stamp in apply).

Why: On 2026-12-25 live Paper (`239d46bdd96b`) suffered two kernel OOM kills (7.03 GB and 7.16 GB anon-rss) and climbed to 6.38 GiB RSS. A 11:03Z heap pprof found 3,032.46 MB (59.23% of the 5,119.44 MB heap) pinned simultaneously in `textureSourceSetRetirePlan` across 362 candidate revisions (1,516.70 MB raw `obj.Body` + 1,515.25 MB unmarshaled `types.Revision`, vs 0.51 MB for `textureSourceSetRetireLoadRows`).

Proof: Not proved live yet. Local `-race` tests (including `TestTextureSourceSetRetireStreamsRevisionsBoundedMemory` covering 48 ~256 KiB revisions, missing `doc_id` metadata, tampered `doc_id` metadata, corrupt body, mismatched ref, replay parity, and bounded heap growth) and two-seat RED review pending; live proof tracked in claim `20261225T1108Z-texture-retire-streams-without-3gib-spike`.

Replaced: Retaining all candidate `objectgraph.Object` bodies and unmarshaled `types.Revision` structs simultaneously in `states []checked` (planner) and `states []entryState` (apply).

Undo: Revert this commit; no tape format, marker format, or SQL index schema changed.
