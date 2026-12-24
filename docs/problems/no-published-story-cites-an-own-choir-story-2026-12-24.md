# No published story cites an own Choir story, so own Texture transclusion never happens (2026-12-24)

Status: Stage 1 (corpus-native own-story citation and reader resolution)
implemented on `lane/story-transclusion`; Stage 2 (`BlockTransclusion` /
`texture_ref` in texturedoc v2) remains open.

## Problem

Own Autopaper stories are not correctly transcluded by other Autopaper stories.
The reader can show a live transcluded Texture one level deep (an expanded
Rothko field) when a citation is a Texture, but no published story cites one of
ours at all, so the path never fires.

## Evidence

- Read-only from Node B's graph: of about **89,600 published source entities**
  from 2026-12-10 to 2026-12-24, **0** name `/pub/texture/` or `choir.news`.
- Of today's **60 newest stories** through the public resolve API, **0 of 165
  references** have `target_kind=story`.
- The last captures of our own pages are **6 on 2026-12-17** (Research can
  capture; Texture has no verb that captures one).
- Code trace:
  - Texture's frame lists related Choir stories with route and read_url and
    tells the desk to cite/transclude them (`internal/texturewrite/frame.go`
    `FrameRelatedHeader`, `wm_bundle.go`).
  - `{{cite}}` accepts only a page with a capture
    (`internal/texturewrite/apply.go`); `{{embed}}` is retired/refused
    (`internal/texturewrite/embed_retired_test.go`).
  - Own-story citations that do happen through an export/capture URL become
    source entities with `target.kind = web_url` and metadata
    `target_route` / `target_kind = story`
    (`internal/texturewrite/apply.go` `entityFor`,
    `internal/texturewrite/citation_target.go`); the platform marks the
    reference `target_kind=story` and backfills display/excerpt/route
    (`internal/platform/publication_citation_sources.go`), and world-machine
    `CiteTranscludes` edges are written (`internal/agentcore/wm_bundle.go`),
    but no in-body transclusion block is emitted.
  - The Exact reader classifies a citation as `kind=texture` only for target
    kinds `texture_span`, `publication_span`, `texture`, `texture_doc` or a
    `texture:` URI (`mobile/AutoradioLab/reader-parse.ts` `isTextureKind`), so
    an own story with `target_route` stays `kind=web`; the live transcluded
    Texture in `mobile/AutoradioLab/source-field.contract` only renders for
    `c.kind == "texture"`.
  - The typed transclusion block (`BlockTransclusion` / `texture_ref`,
    design `texture-typography-columns-and-rothko-transclusion-2026-12-23`
    §4.5) is in no code; the old `transclusions` list only carries quotes.

## Belief

The missing link is upstream of the reader: Texture cannot capture or pin a
published own story to cite it, and `cited_stories` / capture URLs only write
world-machine transclusion edges and reference metadata, not a visible
transclusion. The reader's `kind=texture` recognition of validated
`target_route` is a smaller enabling fix, not the main cause.

## Remaining error

How often Texture tries and is refused for want of an own-story capture is not
yet confirmed from a run's trace. Whether transcluding own stories changes
Paper throughput (more citations/events/calls) is to be measured once live.

## Fix direction

Owner clarification (2026-12-24): existing own Textures/stories are already
saved in the corpus and must **not** be redundantly captured/pinned like web
pages that need a capture. Only genuinely external web sources use capture.

1. Citations that work end to end, corpus-native: resolve a cited related own
   story directly against the stored published revision/route in the corpus
   (no duplicate capture rows; quote checks against stored revision blocks;
   source entity/target kind names the corpus texture/publication directly);
   the frame shows the headline and exact cite form; the Exact reader turns a
   server-validated own-story reference into `kind=texture` /
   `target pub:<route>` so the expanded field shows the live story one level
   deep. Rerunnable proof counts own-story references in published bundles
   (baseline 0) and opens one in the reader.
2. Then the typed `BlockTransclusion` / `texture_ref` in texturedoc v2 (red,
   two seats; v2 lock change), after 1 is live.
