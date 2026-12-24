# A cell's Write and Cast accept input the commit refuses (2026-12-24)

Status: fixed in lane write-cast-checks-in-cell, not yet deployed. Mutation class:
orange (runtime behavior of the cell's choir verbs).

## Problem

Two choir verbs accepted input in a desk cell that the later commit refused, so
the model got no actionable error inside the cell and lost the whole turn:

- `choir.Write` accepted an `@section` reference to a block that is not a
  heading. `texturewrite.Check` did not receive the document's headings (it took
  only a block count), so only `Apply`'s commit check refused it.
- `choir.Cast` accepted a packet that is not valid JSON, or names an unknown
  `publish` mode. The cell staged the Cast; the reducer's `castBodyFromPacket`
  refused it at commit time.

## Evidence

Read in the code on `origin/lane/cell-reason-detail`: `checkOps` skipped the
`@section` heading rule when `headings` was nil, which `Check` passed;
`Tray.Cast` validated only request fields, while `inbox_records.go` parsed the
packet in the reducer. New cell-level tests in
`internal/yaegikernel/texture_cell_verb_checks_test.go` and
`internal/agentcore/desk_cell_write_cast_checks_test.go` observed both inputs
returning nil and staging an intent before the fix. Existing reason-code tests
relied on the Write gap to reach commit refusals.

## Belief

A verb must run the same rule the commit runs, on the same inputs, before
staging, and refuse with the commit's words plus what to do. Check uses the
bound document's blocks, which are the same base blocks the commit checks; a
cell whose document changed since it was shown still meets the commit's stale
base refusal, and headings added in the same script have no base alias yet.

## Remaining error

- Only the synchronous subset is checked in the cell; capture handles and
  quotes, and other reducer-only refusals, still surface at commit time.
- Not proved on staging; local tests only.
