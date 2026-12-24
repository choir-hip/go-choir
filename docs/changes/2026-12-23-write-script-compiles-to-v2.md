---
date: 2026-12-23
title: the Write script compiles to choir.texture_doc.v2 (nothing calls it yet)
class: red
---
What: `internal/texturewrite` gains three pure functions: `ApplyV2` (a Write script over a v2 document), `V2Blocks` (a v2 document back as script text) and `ConvertV1`. Nothing in production calls any of them, so no desk, reader or stored revision behaves differently. `Apply` (v1) shares the parser and materializer through a new `plan` function and behaves as before except in the one case below. The package is in the guest floor, so a deploy moves the floor digest.

One change to live v1 Write. A rewritten block now keeps its own citations' quote tier and span. Before, a token took the last citation in the document with the same capture and quote, so rewriting a paragraph whose citation was a tolerant match could store it as `exact` ([problem](../problems/write-relabels-a-rewritten-blocks-quote-tier-2026-12-23.md)). A new paragraph that copies a quote cited twice with different tiers takes the weaker one. An editor sees this in the publication check's tier; the words and the reader's page are the same. The block alignment now uses memory in proportion to the document instead of old blocks times new blocks (500 MiB for 8,000 paragraphs), with the same pairs.

Why: K24 needs one short authoring verb for Exact Textures, and `WriteV2` takes a whole document as JSON.

Also: the v2 schema (lock 2.1.0) now accepts the citation record Write makes, `quote_tier` and `ref.span` on a `source_ref`, both optional, so `{{cite}}` compiles and cited v1 documents convert. `texturewrite.Base` now refuses a v2 body with `SchemaError` instead of reading it as v1; that one is on live paths (Write, the frame, checks, publish), where no stored v2 prose is expected.

Proof: the lane's tests only; not proved on staging, since nothing writes v2 through this. `Apply` was compared with origin/main's over 68,266 scripts on the fixture bodies: the 510 that differ are all on documents made with a cited block twice. Over 44 fixture bodies 41 convert unchanged (the other 3 are invalid v1) and 165 of 170 blocks write back byte-identical (the other 5 are empty). Random and fuzzed scripts found no lost untouched block and no invalid document. Two red reviews; their findings are fixed here and not re-reviewed.

Replaced: the refusal of new citations; lock 2.0.0 as current.

Undo: revert.
