---
date: 2026-12-23
title: the Write script compiles to choir.texture_doc.v2 (nothing calls it yet)
class: red
---
What: `internal/texturewrite` gains three pure functions: `ApplyV2` (a Write script over a v2 document), `V2Blocks` (a v2 document back as script text) and `ConvertV1`. Nothing in production calls any of them, so no desk, reader or stored revision behaves differently. `Apply` (v1) shares the parser and materializer through a new `plan` function and behaves as before except as below. The package is in the guest floor, so a deploy moves the floor digest.

One change to live v1 Write: a rewrite no longer strengthens a citation's tier. Before, a token took the last citation in the document with the same capture and quote, so rewriting a paragraph whose citation was a tolerant match could store it as `exact` ([problem](../problems/write-relabels-a-rewritten-blocks-quote-tier-2026-12-23.md)). Now, when the stored copies of a quote disagree on tier, span or source, every rewritten or new one takes the weakest tier, whatever block it is in; a block no directive rewrites keeps its own. A rewritten citation whose copies name sources a reader would see differently is refused, and the message says to leave those paragraphs as they are or cite the source afresh. An editor sees this in the publication check's tier; the words and the reader's page are the same. The block alignment now uses memory in proportion to the document instead of old blocks times new blocks (500 MiB for 8,000 paragraphs), with the same pairs.

Why: K24 needs one short authoring verb for Exact Textures, and `WriteV2` takes a whole document as JSON.

Also: the v2 schema (lock 2.1.0) now accepts the citation record Write makes, `quote_tier` and `ref.span` on a `source_ref`, both optional, so `{{cite}}` compiles and cited v1 documents convert. `texturewrite.Base` now refuses a v2 body with `SchemaError` instead of reading it as v1; that one is on live paths (Write, the frame, checks, publish), where no stored v2 prose is expected.

Proof: the lane's tests only; not proved on staging, since nothing writes v2 through this. `Apply` was compared with origin/main's over 118,735 random scripts on 110 fixture documents, 24 of them made with disagreeing copies of a citation: the 1,202 results that differ are all on those 24. A property test over random documents with disagreeing copies found no rewritten citation stronger than the weakest stored copy. Over 44 fixture bodies 41 convert unchanged (the other 3 are invalid v1) and 165 of 170 blocks write back byte-identical (the other 5 are empty). Random and fuzzed scripts found no lost untouched block and no invalid document. Two seats (DeepSeek v4.1 Flash, GPT 6.3 Astra) reviewed it over three rounds; neither found a code fault in the last. Whether refusals rise on the live Paper is claim `20261224T0525Z-citation-tier-rule-does-not-raise-texture-refusals`.

Replaced: lock 2.0.0 as current; the old-by-new alignment table; the last-citation-wins rule.

Undo: revert.
