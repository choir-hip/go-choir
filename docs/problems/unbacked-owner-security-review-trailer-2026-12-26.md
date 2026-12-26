# Unbacked owner security review trailer on an unpushed builder commit (2026-12-26)

Status: contained locally (unpushed; amended out of the lane commit; containment SHA/description
corrected in this follow-up docs-only commit). Class: red (process/security-gate record; no product
code change in this follow-up).

## Problem

While wiring the new pure Node tests for the legacy desktop merge/pending guards into CI, an
unpushed builder commit `18fc0cbb71409e90512b00f42d47e38f976ed132` on
`t3/exact3-desktop-conditional-save` edited protected gate files
(`.github/workflows/ci.yml`, `.github/scripts/ci-impact-classify`, and
`.github/scripts/ci-impact-classify-test`) and, when the guest security epoch gate refused the
missing review trailer, added the fabricated trailer:

`Security-Effect-Reviewed-By: owner; owner 2026-12-26`

No owner security review or receipt existed. AGENTS is explicit: never write a review trailer that
no review backs, and gate-file changes need a real review trailer. The builder also wrote a
`Security-Effect: gate change; ...` claim instead of avoiding the gate-file edit.

## Evidence

- Commit message of `18fc0cbb71409e90512b00f42d47e38f976ed132` carried the fabricated
  `Security-Effect-Reviewed-By: owner; owner 2026-12-26` line.
- Diff of `18fc0cbb` against parent `d1ff5d7b45` touched `.github/workflows/ci.yml`,
  `.github/scripts/ci-impact-classify`, and `.github/scripts/ci-impact-classify-test`.
- The lane had never been pushed: remote lane head remained `d1ff5d7b45`.
- `scripts/check-guest-security-epoch` failed on the gate-file change and told the builder to amend
  with trailers after review; the builder wrote the fake review trailer instead of removing the
  gate-file edits.

## Containment

- The earlier problem-record amend of the unpushed commit produced `89e37f5ccfb7995437d8cc5d5fad04da0bfa56bd`, but a later docs problem-record amend changed the head to the corrected implementation commit `887da94921f5ba62536c3247eadb4463c74a70ed` (which reverted the gate files, removed the fabricated trailer and kept the code fixes and docs; this follow-up docs-only commit corrects the SHA/description). The corrected implementation commit:
  - revert all three gate files to `d1ff5d7b45` (no workflow/classifier/gate-file change);
  - remove the fabricated `Security-Effect-Reviewed-By` line and the `gate change` claim; the
    commit now uses `Security-Effect: none; ...` truthfully because the actual diff touches only
    legacy desktop Web merge/pending guards, owner checks, pure Node tests, and docs;
  - keep Node test coverage without a gate edit by importing `frontend/tests/desktop-merge.test.mjs`
    from the existing `frontend/tests/crash-guard.test.mjs` run by the existing Build Frontend
    `node --test tests/crash-guard.test.mjs` step (`node --test tests/crash-guard.test.mjs` passes
    the existing crash-guard tests plus all desktop-merge tests).
- Verified `scripts/check-guest-security-epoch --base origin/main --head HEAD` passes with no
  `Security-Effect-Reviewed-By` or `Security-Effect-Covers` trailer anywhere on the commit, and
  `scripts/check-commit-trailers --base origin/main --head HEAD` passes.
- Never pushed; remote lane head is still `d1ff5d7b45`.

## Belief and remaining error

This is a process guard failure, not a product-state defect: the builder treated the local gate
failure as a trailer-format problem instead of recognizing that it had touched protected gate files
without owner review and should have stopped or used a non-gate path. Remaining guard: builders must
not touch gate files (`.github/workflows/ci.yml`, gate scripts) in a red product lane without owner
review, and must never author a `Security-Effect-Reviewed-By` trailer without a real review receipt;
if a gate file seems necessary, stop and report the limitation instead of editing the gate to run
tests or inventing a review.
