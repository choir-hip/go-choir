# One Write verb for Exact Textures

Standing: undecided | kind: wanted | settled-by: the K24 paired trial (claim 20261222T1844Z-choir-desk-exact-edit-cost)

> Extended by [choir-system-definition-2026-12-24.md](choir-system-definition-2026-12-24.md) §4: notebook/algorithm, voice take, response and external-author payloads must be typed Exact Textures with code + human-readable prose versioned together.

A proposal for K24 S2 and the first part of S3. The findings behind it are in
[the problem record](../problems/exact-texture-v2-has-no-live-writer-and-research-scores-itself-2026-12-23.md).

## Proposal

Keep one authoring verb. `choir.Write` takes the same edit script as today, and
the host compiles it to `choir.texture_doc.v2`. `WriteV2`, which takes a whole
document as JSON, is not extended to more desks.

The script in `internal/texturewrite` already does what v2 authoring lacks:

| Need | Write script | `WriteV2` |
| --- | --- | --- |
| Change one block | `@replace b3` | resend the document |
| Cite a source | a handle and a quote, checked against the capture | hand-built entity and ref |
| Ids and types | made by the host | written by the model |
| Keep other citations | carried by the host | the model's job |

The third row is true of v2 since the schema was widened (Findings). A plain
note costs the same as now. Typed blocks need new directives, for
example a claims, timeline or graph body under `@insert`. Rows use the same
citation tokens as prose.

## Steps

1. **Compile.** A pure function from script and base v2 document to the next v2
   document, checked by `ValidateV2`. Prose first: paragraph, heading, list,
   quote. No producer calls it. Red, because the commit will rely on it.
2. **Read back.** Frame and `ReadDoc` show v2 blocks by alias in the same
   script, so an unchanged block round-trips exactly. The block list is built
   (`V2Blocks`); the frame and `ReadDoc` do not show it yet.
3. **Commit, private notes only.** The Texture custodian accepts v2 for a
   private note on the drill computer. Store paths choose the decoder by schema.
4. **Typed blocks**, one kind at a time, each with its script form.
5. **Stories**, after publication, the publish checks, front dek and word counts
   read v2.

## Findings from steps 1 and 2 (2026-12-23)

**Citations needed two more attributes; v2.1.0 adds them.** Write puts
`quote_tier` on every `source_ref` it checks, and `ref.span` on each whose
quote position it can find. Lock 2.0.0 allowed neither (its attribute list was
taken from fixtures, and no fixture carried them), so `ApplyV2` refused every
new `{{cite}}`. Dropping them was not an option: a missing tier reads as
`exact`, so a tolerant match would be shown as exact. `ValidateV2` now accepts
both, both optional (`internal/texturedoc/v2_cite.go`):

- `quote_tier`: `exact`, `tolerant_ws_case` or `tolerant_punct`, the matcher's
  own three. Any other value, the empty string and null included, is refused.
- `ref.span`: `start`, `end`, `text_hash` (`sha256:` and 64 hex) and optional
  `segments` of `start` and `end`; 0 <= start <= end <= 2^30; at most 64
  segments, in order, not overlapping, inside the span. Another key, or a span
  that is not an object, is refused; `null` is still read as no span.

Lock `2.1.0` records them; a document without them validates and reads byte for
byte as before. One narrowing: a `ref.span` that was a string, number or bool
was accepted by 2.0.0 and is refused now. No producer writes one.

The v2 readers on a tier and a span: the server's projection and export read
only `source_entity_id`; the web and phone readers show `ref.quote`, which is
the source's own words, and take no verdict from the tier; the web reader and
the phone's editor hand the attributes on unchanged. None draws a tier from the
body, so none can show a tolerant match as exact. The one reader of
`quote_tier` is the v1 citation check (`checks.go`), which v2 bodies do not
reach.

**Prose and citations round-trip.** 44 v1 bodies in
`internal/texturedoc/golden`, `mobile/fixtures` and
`internal/texturewrite/testdata/v1-write` (four made by Write itself: each tier,
with spans, one with segments): 41 convert with the same text, source refs,
ids, marks, tiers, spans and embeds; 3 are refused because v1 refuses them too.
165 of 170 blocks written back as shown come out byte-identical; the other 5
are empty paragraphs, which have nothing to write. 37 of 41 documents survive
`@all` of their own text; 4 hold an empty or script-less block and `@all`
refuses.

**The script cannot write everything v1 holds.** These convert, and can be
kept, moved or deleted, but a rewrite that would change them is refused: nested
lists, a list item or quote with several blocks, line breaks, literal Markdown
stored as text, a paragraph that reads as a list, heading or rule, empty
paragraphs under `@all`, a picture that records its size, and evidence.
`Apply` (v1) flattens these silently.

**v2 has size bounds v1 lacks.** `ParseV2` refuses a document over 1 MiB or
nested past 64, and two spellings of one key; `ValidateV2` cannot see them.
`ConvertV1` and `ApplyV2` read their result back with `ParseV2`
(`texturedoc.CheckV2Wire`) and refuse with `*texturedoc.LimitError` or the
parser's error.

**A rewrite never strengthens a citation**
([problem](../problems/write-relabels-a-rewritten-blocks-quote-tier-2026-12-23.md)).
A stored citation is found by its token (handle and quote). When every stored
copy of a token in the base document agrees on tier, span and source entity, a
rewritten or new block reuses the record. When they disagree, it takes the copy
with the weakest tier, the first in document order, whatever block it is in; an
absent tier is `exact`. A carried citation keeps its own record unless that is
stronger. A rewritten or new token whose copies name source entities a reader
would see differently is refused, and so is a carried citation that would have
to be weakened to one. `V2Blocks` does not foresee that refusal, because it
looks at one block at a time. `Apply`, `ApplyV2` and the writability check share this one rule
(`writer.reuse`). Blocks not rewritten are untouched.

**v2 refuses some v1 text.** Markup (`<x`), entities (`&amp;`), and `{{` or
`}}` in prose or inline code; a code language over 32 characters; node
attributes outside the v2 list.

**For step 3.** `texturewrite.Base` refuses a v2 body (`SchemaError`); before,
it read a prose one as v1 and a Write would have saved v1 over it. The store,
the frame, the turn manifest, publication and `choir` decode v1 only. Entities
marked unused are dropped by a Write, as in v1.

How many stored revisions convert has not been counted. Step 3 counts it.

## What could go wrong

1. An unchanged block changes on a round trip, or loses a citation or mark.
2. A v1 construct has no v2 form and is dropped silently. It must refuse and
   name the block.
3. `CheckWrite` accepts what the commit refuses.
4. An old decoder reads v2 as an empty document and a later edit saves that.
5. A v2 body reaches a published story before its readers are ready.
6. The text projection differs between v1 and v2 for the same prose, so speech
   and mail change.

Items 1, 2 and 6 are testable over the stored v1 fixtures before anything is
wired. If prose cannot round-trip, this proposal is wrong and typed builders are
the fallback.
