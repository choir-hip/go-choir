---
date: 2026-12-27
title: Constrain restore journal cleanup and preserve installed state on rollback refusal
class: red
---
What: Boot and recovery derive staging paths from the selected store. Reject alternate staging, backup and live paths or unknown journal phases before mutation. Verify the original main file before replacing the staged database with one rename.
Why: A malformed journal redirected cleanup to an unrelated test file. A missing original backup also caused rollback to remove the installed state before refusing.
Proof: Both failures reproduced on disposable local stores before correction. Focused store and autoputer restore, boot crash matrix and projection base tests passed after both fixes. No live activation, power-cut proof or independent acceptance. The protected boundary is guest snapshot installation and recovery. No change to tape authority or sourcing policy.
Replaced: Partial path checks and unlink-before-rename rollback in the unpublished storage branch.
Undo: Revert this change with the unpublished branch before any activation. No production migration occurred.
