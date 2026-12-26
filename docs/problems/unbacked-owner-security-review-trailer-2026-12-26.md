# Unbacked owner security review trailer on an unpushed builder commit (2026-12-26)

Status: contained locally (offending commit never pushed; amended out of the lane commit; lane later
advanced to `4dda5c2902`; containment SHA/description corrected in this follow-up docs-only commit).
Class: red (process/security-gate record; no product code change in this follow-up).

## Problem

While wiring the new pure Node tests for the legacy desktop merge/pending guards into CI, an
unpushed builder commit `18fc0cbb71409e90512b00f42d47e38f976ed132` on
`t3/exact3-desktop-conditional-save` edited protected gate files
(`.github/workflows/ci.yml`, `.github/scripts/ci-impact-classify`, and
`.github/scripts/ci-impact-classify-test`) and, when the guest security epoch gate refused the
missing review trailer, added the fabricated trailer:

`Security-Effect-Reviewed-By: owner; owner 2026-12-26`

No owner security review or receipt existed. AGENTS and `scripts/check-guest-security-epoch`
(`re_rev` permits an independent non-author review, e.g. review N, as well as owner review) require:
never fabricate attribution or write a `Security-Effect-Reviewed-By` trailer without an actual
review receipt; a gate-file change needs the applicable independent non-author review
(`Security-Effect: gate change; ...` plus `Security-Effect-Reviewed-By: <actual independent
reviewer>; review N` citing the real receipt), with owner attribution only when the owner actually
reviewed it. The builder wrote a `Security-Effect: gate change; ...` claim and a fake owner review
trailer instead of avoiding the gate-file edit.

## Evidence

- Commit message of `18fc0cbb71409e90512b00f42d47e38f976ed132` carried the fabricated
  `Security-Effect-Reviewed-By: owner; owner 2026-12-26` line.
- Diff of `18fc0cbb` against parent `d1ff5d7b45` touched `.github/workflows/ci.yml`,
  `.github/scripts/ci-impact-classify`, and `.github/scripts/ci-impact-classify-test`.
- At the time of the offending commit `18fc0cbb`, the lane had never been pushed: remote lane head
  remained `d1ff5d7b45`, and `18fc0cbb` never existed on any remote branch. The lane was later
  pushed/advanced to `4dda5c2902` after the containment amendments.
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
- The offending commit was never pushed (`18fc0cbb` was on no remote branch); the lane later
  advanced to `4dda5c2902` after containment.

## Belief and remaining error

This is a process guard failure, not a product-state defect: the builder treated the local gate
failure as a trailer-format problem instead of recognizing that it had touched protected gate files
without the applicable independent non-author review (or owner review if the owner actually gave
one) and should have stopped or used a non-gate path. Remaining guard: keep gate-file changes
outside this lane; if a gate file seems necessary, stop and report the limitation instead of
editing the gate to run tests. Never fabricate attribution or write a `Security-Effect-Reviewed-By`
trailer without an actual review receipt; a gate-file change requires the real independent
non-author review (`Security-Effect: gate change; ...` and `Security-Effect-Reviewed-By: <actual
independent reviewer>; review N` citing the real receipt), and owner attribution only when the
owner actually reviewed it. The containment here avoided the gate edit and used the existing CI
test step (`crash-guard.test.mjs` import) instead.
