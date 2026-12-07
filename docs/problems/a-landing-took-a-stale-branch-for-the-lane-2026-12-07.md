# A landing took a stale local branch for the lane and tried to land a train without its last two commits (2026-12-07)

Standing: governing | kind: happened | settled-by: `scripts/land` refusing a lane whose named branch differs from the head checked out in that lane's worktree, with a test

## Problem

`scripts/land` resolves a lane name to a commit with `git rev-parse` on the
name, which finds a local branch of that name first. The fourth train's
worktree (`.lane/trees/train-4`) was on a branch called `train-4-new`, made
when the train was rebuilt that morning; the earlier branch `train-4` still
existed, two commits behind. Every landing attempt of "train-4" therefore
staged the old branch: the train without the shipper's flush rule and
without the deadline-bound tests, both reviewed and both part of what the
change entry describes. Nothing warned that the branch and the worktree
disagreed.

## Evidence

- The verification run for the fifth attempt (Actions run 47853761026)
  failed `TestSnapshotAsksOnceForManyChunksAndUploadsOnlyWhatTheHostLacks`
  with a message ("want 1 or 2 and 0") that is not in the lane's test file
  (which says "want exactly 1"). The candidate commit was the rebase of the
  train's third-from-last commit.
- `git rev-parse train-4` gave `1af1c37cb`; the worktree's head and
  `origin/lane/train-4` were `2880394d7`. `git cherry` showed the old branch
  held nothing the new one lacks.
- The four earlier attempts never reached the suites (see
  [the evaluation checks record](the-nix-evaluation-checks-stall-the-gates-under-disk-load-2026-12-07.md)),
  so the stale candidate was not seen until the gates passed.
- After `git branch -f train-4 train-4-new` the same lander landed
  `2880394d7` (main run 47863159523, deploy green).

## Belief

The failure was protective by luck: the stale train happened to contain a
timing-dependent test that the missing commits fix. A stale branch whose
tests pass would have landed a train missing reviewed commits, with a change
entry describing behavior that was not there. The lander's input is
ambiguous between "the branch of this name" and "the lane of this name",
and the two can differ whenever a lane's worktree is switched to another
branch.

## Remaining error

Not fixed. The repair is in the lander: resolve a lane through its worktree
when one exists, and refuse when a local branch of the same name points
elsewhere. Until then: after rebuilding a train on a new branch, delete or
move the old branch before landing, and compare the candidate's head with
the lane's head in the lander's first lines.
