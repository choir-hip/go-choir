---
date: 2026-12-31
title: Texture retrieves prior Autopaper stories for attribution
class: red
---
What: Publish-auto Texture frames look up related publications
(`/internal/platform/publications/related`, now admitted for bound guests via
`admitPublishedRead` alongside `/internal/platform/published/search` and
`/internal/platform/published/story`) and fall back to a search of the admitted
opening headline and lead. A two-second budget covers admission and retrieval.
Verified version links and exact excerpts join WorldMachine context as untrusted
data. The frame explains how to cite the route and record it in `cited_stories`.
Also updated `texturewrite.CitesSource` and `texturewrite.CitedCaptureRefs` to
inspect typed `choir.texture_doc.v2`/`v4` bodies (while keeping `Base` refusing
v2 so v1 `Write` cannot overwrite typed revisions), unblocking typed
`BlockTransclusion` story publication.

Why: The reported seven-day sample had no story links or typed transclusions
in 8,431 versions. Fresh stories can have no WorldMachine neighbors, search
snippets lack a version and can differ from verifiable text, and `CitesSource`
previously rejected every typed `choir.texture_doc.v2` body at publish time.

Proof: Local frame, privacy, timeout, citation, and typed v2 `BlockTransclusion`
publication contract tests pass (`evaluateStoryPublish` returns zero hold with
2 independent external outlets + prior Autopaper transclusion). Live uptake is
not yet proved.

Replaced: WorldMachine alone supplied related stories, and `CitesSource` /
`CitedCaptureRefs` rejected typed v2/v4 bodies. WorldMachine context remains
available when Store B fails or the document is ineligible.

Undo: Revert the commit. No storage changes.
