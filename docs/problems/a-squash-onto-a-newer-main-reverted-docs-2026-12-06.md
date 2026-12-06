# A squash onto a newer main reverted docs pushed in between (2026-12-06)

Standing: governing | kind: exists | settled-by: the lead's squash recipe rebases first, and the diff of every landing commit against main is read for files outside the change before it is queued

## Problem

Landing commit `6b8320444` (the parallel image checksum) deleted
`docs/problems/the-papers-disk-changes-faster-than-explained-2026-12-05.md`,
a record pushed to main twenty minutes earlier. Nothing in the change meant
to touch it. A second landing commit, for the Node A follow step, carried
the deletion of the owner's order of work from `docs/big-picture.md`; it
was stopped in the queue before it reached main.

## Evidence

- `git log --diff-filter=AD -- docs/problems/the-papers-disk*`: added by
  `e4c6faa79`, deleted by `6b8320444`.
- The lane was created before `e4c6faa79`. The lead squashed it with
  `git fetch` (earlier, in another command) and then
  `git reset --soft origin/main; git commit`: the index still held the
  lane's older tree, so the one commit recorded "main as it was when the
  lane began, plus the change", which as a diff against the new main
  removes whatever main gained in between.
- The lead noticed only because a later command happened to `ls` the file.
  CI, the gates and both review seats saw nothing: the seats are given the
  diff of the code paths, and the docs checks passed (279 Standing lines
  where the push before had 280; the count was read and not questioned).
- The follow lane's commit `206c9b3b1` showed
  `docs/big-picture.md | 28 ----` in `git show --stat`.

## Belief

One cause, the squash recipe, and it bites only when docs are pushed to
main while a lane is open, which tonight was constant. Earlier landings
of this session used the same recipe.

## Remaining error

The four landings of 2026-12-05 (`a53430f2f`, `90894ba82`, `e2495c2af`,
`bff47ee14`) were checked after this was found: every doc line they
removed is a line their own change replaced. Landings before that day
are unchecked.

## Repair

The record is restored in this commit. The follow commit is rebuilt. The
recipe from now: `git fetch`, `git rebase origin/main`, then squash with
`git reset --soft origin/main`, and `git diff --stat origin/main` is read
before the lane is queued.
