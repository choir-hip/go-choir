---
id: 20261210T0354Z-mutation-class-predicts-main-ci-failure
recorded: 2026-12-10T03:54Z
who: lead
kind: experiment
p: 0.55
settle_by: 2026-12-10T12:00Z
evidence_source: GitHub's list of CI runs for pushes to main and git log of origin/main; a count, read only
status: settled
settled: 2026-12-10T04:00Z
outcome: false
evidence: GitHub's CI runs on main for the 14 days to 2026-12-10T01:10Z, read 2026-12-10: 420 pushes with a success or failure (782 commits), 33 failed on the first attempt, so no widening; running base rate Brier 0.0775 by class against 0.0753 unconditioned; by class green 13 of 273, yellow 8 of 36, orange 5 of 33, red 7 of 78; conditioning on the previous push's result gave 0.0469 (22 of 33 failures follow a failure)
brier: 0.3025
---
Take the pushes to main that have a completed CI run, over the last 14 days,
widened backward to at most 60 days until at least 20 runs failed. A push is
the commits between the previous such run's head and this run's head. Its
class is the highest mutation class named at the end of its commits'
subjects (green, yellow, orange, red, black). The outcome is the run's
conclusion on its first attempt where GitHub gives it, else its recorded
conclusion; cancelled and skipped runs are left out.

Forecast each push's failure with a running base rate, (1 + failed) /
(2 + n) over earlier pushes only: once over all earlier pushes, once over
earlier pushes of the same class.

True if the class-conditioned mean Brier score is lower than the
unconditioned one; false otherwise. No count of runs or failures has been
read.
