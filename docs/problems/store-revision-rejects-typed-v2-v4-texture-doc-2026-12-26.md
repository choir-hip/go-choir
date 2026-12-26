# Store revision path rejects typed `choir.texture_doc.v2` and `choir.texture_doc.v4` documents

Date: 2026-12-26
Class: red (guest-store revision validation, source-graph projection, and embed guard)

## Problem

Creating a Texture revision whose `body_doc` uses `choir.texture_doc.v2` or `choir.texture_doc.v4` is rejected by the guest store with HTTP `400`:

```
invalid texture revision: schema "choir.texture_doc.v4" is not "choir.texture_doc.v1"
```

## Evidence

Live Slice V4-3 drill against `d@e` (`computer-59c902c5d46caecc0a180a8557164e72`):

- `POST /api/texture/documents` -> `HTTP 201` (`doc_id: 8e7eef1a-72d2-4098-9124-19dd8f8809a5`)
- `POST /api/texture/documents/{docA}/revisions` with valid `choir.texture_doc.v4` `body_doc` -> `HTTP 400 {"error":"invalid texture revision: schema \"choir.texture_doc.v4\" is not \"choir.texture_doc.v1\""}`

`internal/platform/publication_structured.go` already handles `choir.texture_doc.v2` and `choir.texture_doc.v4` via `texturedoc.IsTypedSchema`, `ParseTyped`, `ValidateTyped`, and `ProjectTyped`, while `persistBeatIndexV2` bypassed `CreateRevision`. Every guest-store and `textureowner` revision path still unconditionally decodes `body_doc` as `texturedoc.StructuredTextureDoc` (`v1`):

- `internal/store/texture_structured_revision.go` (`prepareTextureRevision`, `decodeStructuredTextureRevision`)
- `internal/store/texture_turn_manifest.go` (`validateTextureTurnSourceManifest`, `textureTurnExpectedSourceRefs`)
- `internal/store/texture_source_graph_derived.go` (`textureTurnProjectSourceSet`)
- `internal/textureowner/texture_evidence_embed.go` (`newEmbeds`)
- `internal/textureowner/tools_texture.go` (`textureToolSourceGraphWriteSet`, `textureToolSourceRefGraphRecords`)
- `internal/textureowner/texture_diagnosis.go` (`textureRevisionSourceMarkerCount`)

## Belief

Typed `v2`/`v4` documents should pass through the exact same store revision validation, owner/public projection check, legacy-sidecar rejection, embed-addition guard, and deterministic source-graph manifest/projection pipeline as `v1`, while keeping `choir.texture_doc.v1` behavior 100% byte-identical.

## Failure list

1. `CreateRevision` / `ValidateCreateRevision` / `POST /api/texture/documents/{id}/revisions` reject valid `choir.texture_doc.v2` and `choir.texture_doc.v4` revisions (`claims`, `chart`, `graph`, `scene`, `transclusion`, `prose`).
2. `prepareTypedTextureRevision` accepts malformed typed documents (presentation field `color`, dangling `scene.target_block_id`, missing `derived_from`, HTML/script in plain text, mismatched `content`, `v4`-only `chart` block in `v2`), or moves `current_revision_id` on refusal.
3. An owner-only typed draft containing only `partial` claim rows (empty public projection) is refused or loses its owner-projected `content`.
4. `validateTextureTurnSourceManifest`, `textureTurnProjectSourceSet`, and `textureToolSourceGraphWriteSet` fail to decode typed `v2`/`v4` documents or disagree on source ref records across `Prose` `source_ref` nodes and typed block `Ref` fields (including `derived_from`), or accept a tampered source graph.
5. `newEmbeds` misses a forged or altered `capsule_evidence` embed inside a typed `v2`/`v4` `Prose` block (including nested inside a prose container), or refuses keeping/deleting/moving an existing embed.
6. `textureRevisionSourceMarkerCount` miscounts or fails on valid typed `v2`/`v4` documents.
7. Pinned `r1` vs `r2` `v4` transclusion round-trip via `textureowner` HTTP handlers fails to preserve `r1` text in `docB` after `docA` advances to `r2`.
8. `choir.texture_doc.v1` validation, projection, embed guard, and source-graph records change behavior.

## Fix

- Add `texturedoc.SourceRefOccurrence` and `texturedoc.WalkTypedSourceRefs(doc DocV2)` so `store` and `textureowner` share one deterministic walker across prose `source_ref` nodes and all typed block `Ref` fields (including `derived_from`).
- Update `internal/store/texture_structured_revision.go` to dispatch `texturedoc.IsTypedSchema(head.Schema)` to `prepareTypedTextureRevision` using strict `ParseTyped`, `ValidateTyped`, `rejectLegacySourceSidecars`, owner & public `ProjectTyped`, content parity check, and canonical marshaling.
- Update `internal/store/texture_turn_manifest.go`, `internal/store/texture_source_graph_derived.go`, and `internal/textureowner/tools_texture.go` to handle typed `v2`/`v4` docs using `texturedoc.WalkTypedSourceRefs`.
- Update `internal/textureowner/texture_evidence_embed.go` (`newEmbeds`) to inspect typed `v2`/`v4` `Prose` blocks recursively (and keep `v1` unchanged).
- Update `internal/textureowner/texture_diagnosis.go` (`textureRevisionSourceMarkerCount`) to count typed `v2`/`v4` refs via `WalkTypedSourceRefs`.

## Remaining error

Until this fix lands and deploys to `d@e`, `scripts/proofs/texture-v4-drill.py` has not been re-run live against `d@e`.
