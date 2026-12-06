---
id: 20261206T1052Z-the-lane-checks-lane-lands-at-its-second-try
recorded: 2026-12-06T10:52Z
who: lead
kind: landing
p: 0.7
settle_by: 2026-12-06T15:00Z
evidence_source: GitHub Actions - the Landing Gates job on the rebased head of lane/ci-lane-checks concludes success at its first attempt, the CI run on the commit pushed to main is green with no re-run (gh run list --commit <sha>), and staging serves that commit
status: settled
settled: 2026-12-06T11:25Z
outcome: true
evidence: landed as d49c50d9b - the Landing Gates job of the lane run on that head concluded success at its first attempt; CI run 47640642583 on main, attempt 1, success; staging serves d49c50d9b.
brier: 0.09
---
After the skip rule and the nix tags (seat 2 accepted the delta, review 4), the lane-checks lane lands: its own job passes on the rebased head and the run on main is green at the first attempt.
