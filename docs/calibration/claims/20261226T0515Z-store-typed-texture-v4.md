---
id: 20261226T0515Z-store-typed-texture-v4
recorded: 2026-12-26T05:15Z
who: builder
kind: landing
p: 0.85
settle_by: 2026-12-28T05:15Z
evidence_source: live run of scripts/proofs/texture-v4-drill.py against d@e after landing and deploy
status: open
---
After `lane/store-typed-texture-v4` lands and deploys to `d@e`, `scripts/proofs/texture-v4-drill.py` (which ships via `lane/choir-desk-v4-polish`) passes live without the HTTP 400 `schema "choir.texture_doc.v4" is not "choir.texture_doc.v1"` refusal. Note: an owner saving a `v2`/`v4` head on a lifecycle story fails closed on v1-only desk `Write`, embed, and story-publish paths.
