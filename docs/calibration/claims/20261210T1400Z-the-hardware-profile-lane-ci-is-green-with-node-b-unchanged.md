---
id: 20261210T1400Z-the-hardware-profile-lane-ci-is-green-with-node-b-unchanged
recorded: 2026-12-10T14:00Z
who: the builder of lane t3/heterogeneous-host-profiles
kind: landing
p: 0.75
settle_by: 2026-12-12T00:00Z
evidence_source: the GitHub Actions run for the lane's head once pushed as lane/<name>, every job .github/ci-required-jobs names for the change; read only
status: settled
settled: 2026-12-10T22:01Z
outcome: true
evidence: GitHub Actions run 48497029164 on lane/heterogeneous-host-profiles (573f306f8) finished success on first attempt with Nix Evaluation Gates, Landing Gates, Vocabulary Gates, Boot Prune Unit Ordering, Docs Truth Check, and Heresy Detector all green; landed on origin/main at 573f306f8.
brier: 0.0625
---
The lane carries nix/choir-site-profile.nix, Node B's hardware statement in
nix/node-b.nix and scripts/test-site-profile-eval.py (commits 5611e87e6 and
2752a4ad9). It is rebased onto origin/main and pushed as a lane branch.

True if that run's required jobs all finish green on their first attempt,
the Nix Evaluation Gates job among them (it runs scripts/gates' nix checks,
including test-site-profile-eval.py and test-site-tools-eval.py). False if any
required job fails for a cause in this lane's diff. A failure from a cause
outside the diff (a flaky job, a runner fault) is retried once, and the claim
is judged on the retry. Unsettled if the lane is never pushed by settle_by.
