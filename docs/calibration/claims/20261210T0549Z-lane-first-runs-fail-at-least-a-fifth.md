---
id: 20261210T0549Z-lane-first-runs-fail-at-least-a-fifth
recorded: 2026-12-10T05:49Z
who: lead
kind: experiment
p: 0.7
settle_by: 2026-12-10T12:00Z
evidence_source: GitHub's list of CI push runs for lane/* branches and each run's attempt 1, read by scripts/choir_desk_step2_lanes.py at the commit that enters this claim; a count anyone can rerun
status: settled
settled: 2026-12-10T06:22Z
outcome: true
evidence: scripts/choir_desk_step2_lanes.py --until 2026-12-10T01:10:23Z (committed at 51a4fd711, run 2026-12-10) printed line R TRUE: 74 of 133 lane first scored runs failed on the first attempt (55.6%); 509 lane runs on 178 lanes, 361 scored; all lane runs 203 of 361 (56.2%), code-changing 179 of 283 (63.3%); main in Step 1 was 33 of 420 (7.9%)
brier: 0.0900
---
Take the CI workflow's push runs on branches named lane/* (never lane/land-*,
and never land-verify/*) in the 14 days to 2026-12-10T01:10:23Z, with the 14
days before as lead-in. A lane's first run is its earliest run, with no run of
the same branch in the lead-in. Its outcome is the run's conclusion on its
first attempt; cancelled, skipped and unfinished runs are not scored.

True if at least 20% of the lanes' first scored runs failed on the first
attempt, which is the line "R" of
scripts/choir_desk_step2_lanes.py --until 2026-12-10T01:10:23Z (more than
twice main's 33 of 420, 7.9%, in Step 1); false otherwise.

Known before recording: a run of the same script with no outcome printed
counted 509 lane runs on 178 distinct lanes in the 14 days (lane CI began on
2026-12-01). A development run of the script on 2026-12-01 only (8 lane runs,
3 lanes) showed 1 of 3 first runs failed, and 3 of 7 scored runs, all at the
Vocabulary Gates step "Check the guest security epoch". No other day's
outcome has been read.
---
