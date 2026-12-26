---
date: 2026-12-26
title: Guest-store persistence and source-graph projection for typed choir.texture_doc.v2 and v4
class: red
---
What: Added typed `choir.texture_doc.v2` and `choir.texture_doc.v4` support to `internal/store/texture_structured_revision.go`, `internal/store/texture_turn_manifest.go`, `internal/store/texture_source_graph_derived.go`, `internal/textureowner/tools_texture.go`, `internal/textureowner/texture_evidence_embed.go`, and `internal/textureowner/texture_diagnosis.go`, backed by a single shared deterministic walker `texturedoc.WalkTypedSourceRefs` in `internal/texturedoc/v2_refs.go`. The `choir.texture_doc.v1` path is unchanged.
Why: The live Slice V4-3 drill on `d@e` (`computer-59c902c5d46caecc0a180a8557164e72`) returned HTTP `400 {"error":"invalid texture revision: schema \"choir.texture_doc.v4\" is not \"choir.texture_doc.v1\""}` when posting a valid `v4` revision to `doc_id: 8e7eef1a-72d2-4098-9124-19dd8f8809a5`, because guest-store revision preparation and source-graph projection decoded only `v1`.
Proof: Not proved live on `d@e` yet (pending review, landing, and deploy); local race-enabled package tests in `internal/texturedoc`, `internal/store`, and `internal/textureowner` verify valid v2/v4 persistence, malformed and post-marshal wire-limit refusals, untrimmed `source_entity_id` refusals, owner-only `partial` claim drafts, manifest/projection parity with tamper rejection (including `ApplyTextureTurnWithSourceGraph` projected-source-set parity and real `textureToolSourceGraphWriteSet` output), forged v4 prose embed refusal, diagnosis marker counting, and pinned `r1` vs `r2` v4 transclusion round-trips. `scripts/proofs/texture-v4-drill.py` ships via `lane/choir-desk-v4-polish`.
Note: An owner saving a `v2`/`v4` head on a lifecycle story fails closed on v1-only desk `Write`, embed, and story-publish paths until those paths migrate to typed documents.
Replaced: Unconditional `texturedoc.StructuredTextureDoc` (`v1`) decoding on typed `v2`/`v4` revisions across store validation, source-graph projection/manifest checks, the `newEmbeds` guard, and diagnosis marker counting.
Undo: Revert the commit; `v1` revisions are unaffected.
