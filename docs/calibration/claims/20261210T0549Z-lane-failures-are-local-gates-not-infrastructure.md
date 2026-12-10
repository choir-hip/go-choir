---
id: 20261210T0549Z-lane-failures-are-local-gates-not-infrastructure
recorded: 2026-12-10T05:49Z
who: lead
kind: experiment
p: 0.75
settle_by: 2026-12-10T12:00Z
evidence_source: the jobs of each failed lane run's attempt 1, read from GitHub by scripts/choir_desk_step2_lanes.py at the commit that enters this claim; a count anyone can rerun
status: settled
settled: 2026-12-10T06:22Z
outcome: true
evidence: scripts/choir_desk_step2_lanes.py --until 2026-12-10T01:10:23Z (committed at 51a4fd711, run 2026-12-10) printed line G TRUE: 193 of 203 failed lane runs (95.1%) have a G or T root failure that is not infrastructure; 6 runs failed only on infrastructure and 11 had an infrastructure root failure; the Landing Gates job failed in 108 of 245 runs, Vocabulary Gates in 97 of 315
brier: 0.0625
---
Over every lane/* CI push run (the set of the claim
20261210T0549Z-lane-first-runs-fail-at-least-a-fifth) that failed on its first attempt
in the 14 days to 2026-12-10T01:10:23Z, take the run's root failures: failed
jobs other than the aggregate "Go Vet + Test + Build". Each is of category G
(a job whose check is a run line of scripts/gates), T (a local go vet, build or
test, bun test, pnpm build, or a script runnable by hand), C (needs the runner,
root or a CI merge base), or I (infrastructure: the failed step is an install,
set up, checkout, cache, download, upload or prune step, or no step failed).
The table is in the script, written before the run.

True if at least 50% of the failed runs have at least one root failure of
category G or T that is not I, which is the line "G" of
scripts/choir_desk_step2_lanes.py --until 2026-12-10T01:10:23Z; false
otherwise. This is an upper bound on what a lane could have caught by running
the gates and tests first, not a count of what it did run.

Known before recording: docs/problems/ci-apt-install-on-hosted-runners-blocks-deploy-2026-11-11.md
and commit 2b15bb718 record seven lane runs on 12-08 and 12-09 that failed at
the PostgreSQL install on ubuntu-26.04 runners; they count as I. The
development run on 2026-12-01 had 3 of 3 failed runs with a G root failure.
---
