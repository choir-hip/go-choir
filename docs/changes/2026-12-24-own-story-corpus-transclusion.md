---
date: 2026-12-24
title: Corpus-native own-story citations and nested Texture transclusion (Stage 1)
class: red
---
What: Own Autopaper/Choir stories are now cited and transcluded directly from
their stored active public `choir.publication_version` objects in the corpus —
never redundantly captured into `choir.web_capture` rows.

- `internal/texturewrite`: adds `PublicationBlocks(bodyDoc, content)` (v2
  bodies strictly projected through `texturedoc.PublicViewV2`, failing closed on
  malformed v2), `ParsePublishedStoryRef` (canonical version ID, `pub:` route,
  bare/versioned `/pub/texture/...`, `pub-<32hex>`, own-host story/export URLs),
  `publication_span` `SourceEntity` output (`target.uri = "pub:<permalink>"`,
  `evidence.open_surface = "texture"`, full story metadata), tailored
  corpus-native `ErrNotCaptured` hint, and `FrameRelated.Title` + updated
  `FrameRelatedHeader` teaching `choir.ReadCapture("/pub/texture/...", 0, 0)`
  and `{{cite /pub/texture/... "exact quote"}}`.
- `internal/platform`, `internal/proxy`: adds
  `GET /internal/platform/published/story` (reusing `admitPublishedRead` and
  bound-guest allowlist beside `published/search` and `published/ask`); extends
  `resolveAnchors`, `reliesOnEdges`, and `enrichPublicationCitations` to verify
  and link `choir.publication_version` anchors directly with zero `web_capture`
  lookup and zero `cites_capture` edges.
- `internal/researchtools`, `internal/yaegikernel`, `internal/textureprompts`,
  `internal/agentcore`: routes own-story reads in `CorpusdCaptureSink.ReadCapture`,
  `TextureCaptures.CaptureBlocks`, and `researchtools.readPage` directly to
  `/internal/platform/published/story` (zero HTTP fetch, zero capture writes);
  resolves related story headlines and live routes via `PublishedStoryReader`
  (cached, no stale-title guess when corpusd is configured); updates Texture
  prompt v10 and `ReadCapture`/`Write` summaries within `texturePromptBound`;
  enforces Law L9 and emits `CiteTranscludes` without `CiteSupports` for corpus
  publication citations; skips capture-desk compression audits for corpus reads.
- `mobile/AutoradioLab/reader-parse.ts`: promotes `publication_span` and
  server-validated `target_route` references to `kind = "texture"`,
  `target = "pub:<route>"` (preserving pinned `/v<n>` permalinks when the bare
  route matches the server-validated route, ignoring forged metadata, and
  respecting server `target_kind = "external"` overrides) so `SourceExpanded`
  renders nested live `TranscludedDoc` one level deep.

Why: Read-only baseline showed **0** of ~89,600 published source entities and
**0 of 30** refs across the top 15 front stories cited an own Choir story
(`docs/problems/no-published-story-cites-an-own-choir-story-2026-12-24.md`).
Texture had no way to read/cite an own story without a web capture, related
story links guessed stale-title slugs, and the Exact reader dropped
server-validated `target_route` into `kind = "web"`. Per owner direction
(2026-12-24), existing own stories stay corpus-native with zero duplicate
capture rows.

Proof: Unit and integration tests cover `PublicationBlocks` (v1, v2 `PublicViewV2`,
fail-closed bad v2, plain fallback), `ParsePublishedStoryRef`, `publication_span`
publish with 0 `web_capture` rows, anchor/hash/manifest tampering refusal,
`relies_on`, `CiteTranscludes`, Law L9, `ReadCapture`/`readPage` zero-write
routing, proxy carve-out, `reader-parse.ts` P18/P19 + all golden docs +
`unfolding-transclusion.test.ts`, and `scripts/proofs/story-transclusion-corpus.py`.
Not proved live yet; claim
`20261224T2250Z-own-story-corpus-transclusion-lands-zero-captures`.

Replaced: Stale-title guessed links in Texture's `Related Choir stories` frame
and `read_url` prompts instructing Texture to treat own stories as web captures.

Protected surfaces: `internal/agentcore/`, `internal/texturewrite/`,
`internal/yaegikernel/`, `host:internal/platform/guest_reach.go`,
`host:internal/proxy/guest_reach.go`, `host:internal/proxy/guest_authority.go`,
canonical publication anchor resolution and `relies_on`.

Expedite: `Ring-Expedite: unblock corpus-native own-story citations and nested Texture transclusion`.

Undo: `git revert <sha>`. If rolling back `internal/textureprompts/texture.yaml`
only, restore v9's body under version `11` because prompt versions only rise.
Note that `internal/texturewrite` and `internal/yaegikernel` are in the guest
floor, so deploying or reverting restarts the Paper guest once.
