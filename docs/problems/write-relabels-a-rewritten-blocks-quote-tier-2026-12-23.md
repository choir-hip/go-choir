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

Tests over `internal/texturewrite/testdata/v1-write/exact.json` with its cited
paragraph copied, one copy `exact` and one `tolerant_punct`, seen failing in
`citation_tier_test.go`: rewriting the `tolerant_punct` words stored `exact`.
Choosing by position does not repair it. With the rewritten block's own
citations first, in order, `@all`, a range that merges both paragraphs and a
paragraph holding both copies still stored `exact`. So did the carry of a
dropped token, which kept the first copy of a block and discarded the weaker
one. No stored revision has been checked for it: the number of relabelled
citations in production is unknown.

## Fix

One rule with no notion of position, per token (handle and normalized quote)
over the whole base document (`writer.reuse`, `apply.go`). Copies that agree on
tier, span and source entity: the last, as before. Copies that disagree: every
rewritten or new token takes the one with the weakest tier, the first in
document order; an absent tier is `exact`. A carried citation keeps its own
record unless it is stronger than that. If a rewritten token's copies, or the
copy a carried citation would be weakened to, name source entities a reader
would see differently, the Write is refused with the line and both ids.
A rewrite may understate a match, never overstate it.

## Remaining

- In a document whose copies disagree, rewriting the block that holds the
  stronger copy weakens it.
- A block not rewritten keeps its own citations. When two blocks read the same
  and a Write keeps one of them, the text does not say which was meant, and the
  first is kept with its tier.
- A token written with another handle for the same capture (a frame handle or a
  URL) is checked afresh against the capture, so its tier is that check's.
- One paragraph that cites the same quote twice under two titles, rewritten with
  the words and neither token, carries only the first citation. Older than this
  change.
- Citations relabelled before the fix stay as stored.
