---
date: 2026-12-24
title: a cell's Write and Cast refuse before staging what the commit would refuse
class: orange
---
What: two choir verbs now return the commit's own refusal inside the desk cell
instead of staging a turn that the reducer refuses after the cell:
- `choir.Write` runs `texturewrite.Check` with the document's base blocks, so
  `@section` on a block that is not a heading is refused in the cell, by the
  same `checkOps` rule and words `Apply`'s plan uses. `Check` now takes `[]Block`
  instead of a block count; `baseHeadings` is shared by Check and plan.
- `choir.Cast` (through `Tray.Cast`) runs `types.ParseCastBody`, the reducer's
  own packet parser, before staging. A packet that is not valid JSON, or whose
  `publish` is not `auto`, is refused in the cell. The message adds what to do:
  pass the packet as a JSON object (a Go map literal or a JSON string).
  A field of the wrong type is named with what it is and what it must be.
Both verbs stage nothing on refusal. A refused Write was already remembered, so
a Done after it is refused; a refused Cast now is too, for any reason, until a
later Cast in the cell stages. Without that, a cell that ignored the error
would commit its Write and Done and close the request with the dispatch lost.

Why: the cell accepted these two inputs and the commit later refused them, so a
cell hit a commit failure and lost the whole cell's turn instead of getting an
error it could fix inside the cell.

Proof: local tests only; not proved on staging. Failing first through real cells,
then passing after the change:
- `internal/yaegikernel`: `TestCellWriteChecksSectionTargetIsAHeading` and
  `TestCellCastChecksPacketBeforeStaging` cover refusal with no staged intent
  and acceptance of heading `@section`, paragraph `@replace`, JSON object,
  JSON-string object, empty and `null` Cast packets; whole uncached package
  passes.
- `internal/agentcore`: `TestDeskCellWriteAndCastRefuseBeforeStaging` runs a
  real Texture desk cell and checks the same; the whole uncached package passes
  in 6 shards via `scripts/go-test-runtime-shards` (0 failures).
  `TestDeskCellReasonCodesReducerRefusalsFromRealPaths` now reaches its
  `write_script` and `other` commit refusals through paths the cell accepts.
- `internal/texturewrite`: `TestCheckRefusesSectionOnANonHeadingLikeApply`
  asserts Check and Apply return the same refusal; whole uncached package
  passes.
- `internal/types`: whole uncached package passes.
- `internal/yaegikernel`: `TestCellDoneRefusedAfterARefusedCast`.

Known gaps, where the commit used to refuse the whole turn and the cell now
only prints the refusal:
- only the latest Cast is remembered, so a refused Cast followed by a different
  Cast that stages does not stop Done;
- a Done called before the refused Cast still commits;
- a Wait after a refused Cast commits, and an owner request with nothing else
  working on it then closes as "nothing is working on it".

No recorded turn replay changes: replay reproduces recorded outcomes and does
not re-run checks, and the new Cast advice changes only the error text.

Replaced: `texturewrite.Check`'s block-count signature with no headings (so
`@section` was unchecked in the cell), and the reducer-local `castBodyFromPacket`
in `internal/agentcore/inbox_records.go`, now `types.ParseCastBody` shared with
the cell.

Undo: revert the commit. Previously recorded turns and revisions are unaffected.
