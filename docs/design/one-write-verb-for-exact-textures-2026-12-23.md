# One Write verb for Exact Textures

Standing: undecided | kind: wanted | settled-by: the K24 paired trial (claim 20261222T1844Z-choir-desk-exact-edit-cost)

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

A plain note costs the same as now. Typed blocks need new directives, for
example a claims, timeline or graph body under `@insert`. Rows use the same
citation tokens as prose.

## Steps

1. **Compile.** A pure function from script and base v2 document to the next v2
   document, checked by `ValidateV2`. Prose first: paragraph, heading, list,
   quote. No producer calls it. Red, because the commit will rely on it.
2. **Read back.** Frame and `ReadDoc` show v2 blocks by alias in the same
   script, so an unchanged block round-trips exactly.
3. **Commit, private notes only.** The Texture custodian accepts v2 for a
   private note on the drill computer. Store paths choose the decoder by schema.
4. **Typed blocks**, one kind at a time, each with its script form.
5. **Stories**, after publication, the publish checks, front dek and word counts
   read v2.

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
