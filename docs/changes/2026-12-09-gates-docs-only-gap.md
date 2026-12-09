---
date: 2026-12-09
title: a docs-only gap to main is not a reason to refuse a lane run
class: yellow
---
What: `scripts/gates --ci` and `--nix` refused whenever origin/main was not an ancestor of HEAD. They now accept the gap, and print one line naming it (commit count, base and origin/main short SHAs, "docs-only"), when every path any commit of `merge-base..origin/main` touches is docs-like by `is_docs_like_path`, read from origin/main so a lane cannot loosen it, and none is a path any commit of the lane touches (the union of its commits, so a touched and reverted path counts). It fails closed: a non-docs path, an overlap, a missing, empty or unsourceable classifier, a classifier that exits or execs while sourced (acceptance needs a sentinel printed after the loop), a grep status other than "no match", or any git error refuses with the old message. The scripts the gate itself sources or runs (`land-timing.sh`, `gates-self-certifying.txt`, `lane-run-green`, `land`, `land-queue`, `land-stage.sh`) are no longer docs-like in `ci-docs-like-paths`; that stricter list governs only once it is on main. The logic is `gates_docs_only_gap`; `scripts/selftest-gates-docs-gap` drives it in throwaway repos.
Why: lanes wait in an ordered landing queue, and any docs push to main turned every queued lane's run red though a docs-like path needs no CI by the repo's own definition.
Proof: not proved. The selftest passes locally; no lane run has shown it. Known limit: a docs-only gap that adds or settles a calibration claim is accepted here, but `check-entries --base` can still fail it against origin/main; the comments in `scripts/gates` and `lane-run-green` that say a lane must contain main are not yet reconciled.
Replaced: the unconditional ancestor refusal.
Undo: revert the commits of this change.
