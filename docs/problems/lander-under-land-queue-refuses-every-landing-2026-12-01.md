# The new lander refuses every landing run through land-queue

Standing: governing | kind: happened | settled-by: the log of scripts/land-queue for lane flaky-bodycap on 2026-12-01 and candidate run 46758940296

**Problem.** The Actions lander landed as d1277498b. The first landing
through it (`scripts/land-queue --wait-staging flaky-bodycap`) pushed a
candidate, waited eleven minutes for run 46758940296, and then refused:
"the tree being landed has a different .github/ci-required-jobs than the
one this lander was started from". The two tables are the same file.

**Evidence.** `scripts/land-queue` copies `land` into its own stage folder
and runs it from there. `land` then stages the required-jobs program, the
table and the classifier from paths beside itself, which do not exist in
the queue's stage folder. Each copy ends in `|| true`, so nothing is said.
The comparison against the missing table reads as "different".

**Belief.** Every landing through `land-queue` is refused the same way;
`scripts/land` run directly from a checkout works, which is the only way
the tests ran it. Five review rounds did not see it because the reviewers
read `land` and `land-queue` as text and the chain between them was in
neither test.

**What it did not do.** It pushed nothing to main: the failure is a
refusal. The cost is time and a landing path that does not work.

**Repaired** 2026-12-01 in 583a20b8e: one staging rule (`scripts/land-stage.sh`), a start-time refusal that names a missing file, the table compared before the candidate push, and a test of the real queue-to-lander chain. Proved by the next landing, a4d607e26, through the default under the queue (candidate run 46768492745).

**Found by that landing.** `land-queue --wait-staging` waited the full hour and exited 4 for a tests-only change, which CI never deploys; the wait should end when main's run shows the deploy was not needed. Not fixed.

**Remaining error (before the repair).** Until the fix lands, landings use `--verify local` or
`--verify vm`. The lane shortcut is also unproved.
