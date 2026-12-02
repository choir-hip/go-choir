---
id: 20261202T0010Z-staging-fix-lands-and-default-path-works
recorded: 2026-12-02T00:10Z
who: lead
kind: landing
p: 0.5
settle_by: 2026-12-02T12:00Z
evidence_source: scripts/land --verify local lander-staging (exit code); then scripts/land-queue --wait-staging flaky-bodycap with no --verify flag (exit code, the candidate run id, main's CI run)
status: settled
settled: 2026-12-02T01:30Z
outcome: true
evidence: scripts/land --verify local lander-staging exited 0 (583a20b8e); scripts/land-queue flaky-bodycap, attempt 1, pushed candidate land-verify/a4d607e262-77100-1796167109, run 46768492745 "succeeded, required jobs ran", pushed a4d607e26 to main, no land-verify branch left on origin, main run 46770364406 green in 383 s. The queue then exited 4 after waiting an hour for a deploy that a tests-only change never makes; that wait is outside this claim and is recorded as a defect.
brier: 0.25
---

The staging fix (lane lander-staging) lands on its first attempt, and the
next landing (lane flaky-bodycap) then goes through the default Actions
verify under land-queue on its first attempt: candidate pushed, run green
with the required jobs, commit on main, candidate branch deleted, main's
run green. False on any second attempt, unknown exit or fallback for the
second landing. Priced at 0.5 because the last two forecasts of this kind,
at 0.6 and 0.65, were both false on the first-attempt term.

Review record for the staging fix: seat 1 sent the first version back
(per-file fallback into the temporary directory's parent) and accepted the
amended one; seat 2 accepted the first version and sent the amended one
back on the claim that the table is written under ci/ while it is read
from the stage root. The lead checked scripts/land-stage.sh: both branches
write `$d/ci-required-jobs.tsv` at the stage root, the selftest runs the
real chain green (229 checks), so the finding is rejected as a misread and
the same candidate is not sent again.
