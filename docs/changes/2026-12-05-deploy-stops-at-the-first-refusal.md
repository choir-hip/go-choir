---
date: 2026-12-05
title: the deploy stops at the first refused refresh and keeps its way back
class: red
---
What: in `.github/scripts/node-b-ci-deploy` the active-computer refresh loop ends at the first computer whose refresh is refused or fails (a deferral, a skip or an already-current computer still lets the loop go on), the frontend and host-service installs leave `-previous` alone when the current pointer already holds the release being installed, and the incomplete record gains a `refresh` object: the computer that stopped the loop, its refusal text (one line, credential-shaped strings blanked, at most 300 characters), the computers refreshed and the computers not asked. This is Design A parts 1 to 3 of the host-deploy rollback proposal; part 4 (the contract text) and Designs B and C are not built.
Why: on 2026-12-03 the paper's computer was asked to restart after another computer's refresh had been refused with a kind field count mismatch, and the re-run of the same commit overwrote `frontend-previous` and every `<service>-previous` with the new release, destroying the manual way back ([problem record](../problems/a-failed-host-deploy-is-never-rolled-back-2026-12-05.md), [proposal](../design/host-deploy-rollback-proposal-2026-12-05.md)).
Proof: `scripts/test-node-b-ci-deploy-refresh.sh` (run by `scripts/gates`) cuts the real refresh stage, record function and pointer installs out of the program and runs them with a fake curl; 3 of its 7 cases failed before the change and all 7 pass after. Not proved: a real deploy, real vmctl answers, GNU tool behaviour on the host (the test ran on macOS), the effect of a refusal text a real vmctl might send.
Replaced: a loop that remembered a failure, asked every later computer and exited only after all were tried; an install that always replaced `-previous`.
Undo: revert the commit that changes `.github/scripts/node-b-ci-deploy`; the test file may stay and then fails by design.
