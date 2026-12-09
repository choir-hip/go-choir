---
id: 20261209T1730Z-guest-security-gate-change-lane-ci-green-first-run
recorded: 2026-12-09T17:30Z
who: orchestrator (object graph mission)
kind: landing
p: 0.65
settle_by: 2026-12-10T12:00Z
evidence_source: the first GitHub Actions run of lane sec-capture-scope at its pushed head, read with gh run list --branch lane/sec-capture-scope
status: settled
settled: 2026-12-09T18:18Z
outcome: true
evidence: lane run 48365232448 on d5190b916 green on its first run (watch-first-fail 18:18:31Z); land10 FAST path, pushed to main d5190b916
brier: 0.122
---
The guest-security gate change in the proxy and corpusd (lane sec-capture-scope) passes every job .github/ci-required-jobs names on the first lane CI run after its first push, with no fix commit. Local suites of the touched and importing packages, the repo gates and the nix eval of both systems were green before the push. The scorecard's 0.6 to 0.8 band came true 66% of the time, and two of the last three lane-CI-first-run claims were false, so the claim sits at 0.65.
