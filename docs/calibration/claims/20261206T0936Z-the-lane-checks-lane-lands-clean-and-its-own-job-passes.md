---
id: 20261206T0936Z-the-lane-checks-lane-lands-clean-and-its-own-job-passes
recorded: 2026-12-06T09:36Z
who: lead
kind: landing
p: 0.5
settle_by: 2026-12-06T14:00Z
evidence_source: GitHub Actions - the "Landing Gates" job of the run on the rebased head of lane/ci-lane-checks concludes success at its first attempt (it has only ever been seen to refuse, on a head that did not contain main), and the CI run on the commit pushed to main is green with no re-run (gh run list --commit <sha>)
status: settled
settled: 2026-12-06T10:05Z
outcome: false
evidence: GitHub Actions run 47634066366 on the rebased head ae9caed9b - the Landing Gates job concluded failure at its first attempt, one of 58 checks failing (scripts/test-home-role-eval.py, which landed on main after the lane's table was made and fails when nix is absent; the job has no nix). The landing was stopped and nothing reached main.
brier: 0.25
---
The lane that makes CI run the landing gates on a lane push lands at the first try: its new job passes on its own rebased head and the run on main is green with no re-run.
