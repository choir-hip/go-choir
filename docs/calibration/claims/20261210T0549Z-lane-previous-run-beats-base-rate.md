---
id: 20261210T0549Z-lane-previous-run-beats-base-rate
recorded: 2026-12-10T05:49Z
who: lead
kind: experiment
p: 0.75
settle_by: 2026-12-10T12:00Z
evidence_source: GitHub's list of CI push runs for lane/* branches and each run's attempt 1, scored by scripts/choir_desk_step2_lanes.py at the commit that enters this claim; a count anyone can rerun
status: settled
settled: 2026-12-10T06:22Z
outcome: true
evidence: scripts/choir_desk_step2_lanes.py --until 2026-12-10T01:10:23Z (committed at 51a4fd711, run 2026-12-10) printed line P TRUE: 361 scored lane runs, previous run on the same lane 0.2439 against unconditioned 0.2497 (a difference of 0.0058); after a failure 90 of 136 failed, after a success 17 of 49, with no earlier run 96 of 176
brier: 0.0625
---
Over the scored lane/* runs of the claim
20261210T0549Z-lane-first-runs-fail-at-least-a-fifth in time order, forecast each run's
first-attempt failure with a running base rate, (1 + failed) / (2 + n) over
earlier scored runs only: once over all earlier runs, once over earlier runs
whose previous scored run on the same branch had the same result (failure,
success, or none when it is the lane's first). Brier is the mean of
(forecast - outcome)^2.

True if the same-lane conditioned Brier is lower than the unconditioned one,
which is the line "P" of scripts/choir_desk_step2_lanes.py --until
2026-12-10T01:10:23Z; false otherwise. On main in Step 1 the previous push's
result beat the unconditioned rate (0.0469 against 0.0753) while mutation
class and package did not.

Known before recording: the development run on 2026-12-01 (7 scored runs)
gave 0.3026 same-lane against 0.2978 unconditioned, which is too few to say.
---
