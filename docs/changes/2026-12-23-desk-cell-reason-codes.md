---
date: 2026-12-23
title: failed desk cells carry fixed reason codes
class: orange
---
What: every failed desk cell's `runtime: cell` console line now appends
`reason=<code>` after the existing keys, plus `verb=<Name>` when the failure
names a choir verb on the desk's own surface table. The fixed codes are
`undefined_name`, `unknown_verb`, `wrong_arg_count`, `wrong_type`,
`wrong_result_count`, `import_refused`, `syntax_error`, `unterminated_string`,
`redeclared`, `definition_loop`, `compile_panic`, `panic`, `timeout`, `worker_dead`, and `other` for compile,
runtime, timeout and poisoned failures; reducer refusals use `quote_not_found`,
`disclosure_refused`, `stale_base`, `changes_nothing`, `address_not_allowed`
and `other`. The per-desk `DeskCellStats` (served as `desk_cells` on
`/api/runtime/observability`) gains a `reasons` map of those code counts, and
the run's `desk.cell.summary` event gains `reasons` for its failed cells.
The line's existing prefix and key order are unchanged. A verb is emitted only
from the desk's fixed surface table (`yaegikernel.DeskImportSet`), never copied
from an error message; an invented verb is only `unknown_verb` with no
`verb=` key. The kernel's `DiagKind` and the reducer stage decide the class
structurally first; text matching only splits the phases the kernel does not
split, reads only the first line, and unmatched text becomes `other`. No cell
source, identifier, quote, stored value, path, address or message text reaches
the line, counters or summary event. Yaegi does not reject unused variables or
imports in a cell, so no `unused` code was added: every emitted code is reached
by a real failing cell or refusal.

Why: 13 to 17% of live Paper desk cells fail to compile and the line said only
`class=compile`, so a wrong verb or argument count could not be told from an
ordinary Go mistake (docs/problems/exact-texture-v2-has-no-live-writer-and-
research-scores-itself-2026-12-23.md section 3). Prompts and verbs could not be
fixed from evidence.

Proof: local only, not proved on staging. Tests written first:
`TestDeskCellReasonCodesFromRealCells`,
`TestDeskCellReasonCodesReducerRefusalsFromRealPaths` (every fixed code
reached by a real failing desk cell, real texturewrite validation or real
reducer/disclosure refusal) and `TestDeskCellReasonOutputsLeakNoErrorText`
(errors carrying secrets, quotes, newlines and `key=value` forgeries leave
none of it in console lines, per-desk counters or the summary event). Run with
`GOFLAGS=-mod=mod go test -race ./internal/agentcore -run 'TestDeskCell|TestObservabilityServesDeskCells' -count=1`
and `GOFLAGS=-mod=mod go vet ./internal/agentcore`; both green. Settle on
staging by reading `desk_cells.reasons` and a closed Paper run's
`desk.cell.summary` `reasons` and the console reason counts; claim
`20261224T0355Z-desk-cell-most-common-compile-reason` predicts the live mix.

After review: common failures of the interpreter itself had landed in `other`.
`definition_loop` is a top-level definition Yaegi cannot resolve, often because
of an undefined name; `compile_panic` is a Yaegi panic while compiling, such as
`return 5` or a non-bool condition. A missing name in an ordinary package is
now `undefined_name`, and a wrong result count names its verb. Known limits:
`choir.Write(1, 2)` and `choir.Records(5)` name no verb in Yaegi's first line,
so they carry none; and a string literal the message quotes can steer which
fixed code or table verb is chosen, though none of its text gets out.

Replaced: the bare `class=compile`/`class=reduce_refused` line and the class-only
per-desk and summary counters. `desk_cells` gains `reasons` only when a desk
has a failure; existing flat keys stay.

Undo: revert the commit. Lines and stored events already written remain readable
as fixed tokens; no migration is needed.
