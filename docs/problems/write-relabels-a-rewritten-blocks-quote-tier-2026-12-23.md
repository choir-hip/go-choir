# Write relabels a rewritten block's quote tier (2026-12-23)

Status: fixed in lane write-compiles-v2, not yet deployed. Mutation class: red
(Texture canonical writes, live v1 `texturewrite.Apply`). Found by review of the
v2 compile lane; the code is v1's own.

## Problem

A citation token copied from the frame (`{{cite <capture> "quote"}}`) reused the
stored citation that came LAST in the document among those with the same capture
and quote, whatever its `quote_tier`, `ref.span` or source entity. Rewriting a
block whose own citation was `tolerant_punct`, in a document that cites the same
words as `exact` further down, stored the block's citation as `exact`. The
publication check then reports a punctuation-tolerant match as an exact one.

## Evidence

A test over `internal/texturewrite/testdata/v1-write/exact.json` with its cited
paragraph duplicated (b2 `tolerant_punct`, b3 `exact`): `@replace b2` with
"New " and its own script text stored `exact` on b2
(`citation_tier_test.go`, seen failing). No stored revision has been checked for
it: the number of relabelled citations in production is unknown.

## Fix

A rewritten block's tokens take that block's own citations, in order. Any other
token takes one of the document's: the last when they agree on tier, span and
source, otherwise the first of the weakest tier. No tier is written that no
candidate had.

## Remaining

Under `@all` or a range rewrite, "that block" is the old block the new one is
paired with (same kind, in order), so words moved between blocks take the
paired block's citation of the same quote. Citations relabelled before the fix
stay as stored.
