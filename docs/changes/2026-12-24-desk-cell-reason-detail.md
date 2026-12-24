---
date: 2026-12-24
title: desk cell reasons carry fixed type, count, panic and Texture refusal detail
class: orange
---
What: a failed desk cell's `runtime: cell` console line says more, in fixed
tokens only, after `reason=`:

- `got=` and `want=` for `wrong_type` (a type from a fixed table) and
  `wrong_result_count` (one digit). For mismatched operands they are the left
  and the right one.
- `cause=` for a panic: `index_out_of_range`, `nil_map`, `nil_pointer`,
  `type_assertion` or `other`.
- `verb=` for a wrong type, argument count or result count whose line is one
  statement with one choir call. A line with two choir calls, or with an odd
  number of backticks (the end of a multi-line string), names none. An error in
  a plain function anywhere on that line still names the verb, and so can a
  line that ends one multi-line string and starts another.
- Nine reducer refusals that all read `other`: `fed_records_unread`,
  `turn_shape`, `citation_unresolved`, `write_script`, `request_fields`,
  `run_not_writable`, `story_limits` (a run-on paragraph, a story too long to
  grow, sentences that only restate), `request_open` and `done_refused`.

A refusal is read by its fixed opening, so story text quoted after it cannot
pick the code. The exception is a refused script line, whose own words can. The reasons also reach `desk_cells.reasons` and the
`desk.cell.summary` event; the other fields are on the console line only. No
cell's behaviour and no text a model reads changed.

Why: on the live Paper from 04:53Z to 06:08Z on 2026-12-24, 15 of 22 Texture
compile failures were `wrong_type` and 7 of 8 Texture refusals were `other`,
which does not say what to fix.

Limits: a citation without its quoted words still reads `quote_not_found`.

Proof: not proved on staging. Local tests reach the codes and tokens through
real cells, a real fold refusal and the real Texture committer, except
`story_limits` (the real refusal text, classified directly), `request_open` and
`done_refused` (their fixed openings). A test feeds secrets through the errors
and finds none on the line, the counters or the event. Claim
`20261224T0707Z-texture-refusals-stop-reading-other`.

Replaced: `other` for those refusals, and a line without types or causes.

Undo: revert the commit. Older lines and events stay readable.
