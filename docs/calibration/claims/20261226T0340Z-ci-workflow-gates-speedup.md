---
id: 20261226T0340Z-ci-workflow-gates-speedup
recorded: 2026-12-26T03:40Z
who: exact-web-orchestrator
kind: landing
p: 0.78
settle_by: 2026-12-27T03:00Z
evidence_source: GitHub Actions lane CI and main CI runs read with gh run view --json jobs after landing CI-1
status: settled
settled: 2026-12-26T06:15Z
outcome: true
evidence: (1) lane CI 51895147584 (153986498, success): all 4 Nix Evaluation Gates shards finished under 7m (shard 0/4 260s, shard 1/4 207s, shard 2/4 255s, shard 3/4 214s; max 4m20s vs ~18m single job, 4.07x speedup); (2) mobile-only lane CI 51906855720 (59ee6ccb4, success): Nix Evaluation Gates (shard */4) (job 160483309347) concluded skipped in 0s while Autoradio Shared-Code Tests (job 160483307733) passed in 55s (39.69s test step); (3) main CI 51899962554 (153986498, success): reuse_pr_run skipped Linux Root Proofs, Autoradio Shared-Code Tests, and Guest Floor Digest Is Commit-Free while Vocabulary Gates (121s) and Desk Protocol Lock (265s) ran and passed with all required gates green.
brier: 0.0484
---
After landing Lane CI-1 on main, (1) all four Nix Evaluation Gates shards complete in under 7 minutes each on GitHub Actions (down from ~18 minutes in one job), (2) a lane push whose changed paths are all classified nix_gates=false (for example mobile/AutoradioLab/*.ts, or a docs/changes/*.md that no Nix check reads; not the Nix-read documents such as docs/system-map.md, nor skills/) skips all four Nix shards, and (3) a main push reusing a green lane CI run skips Linux Root Proofs (and may also skip Autoradio Shared-Code Tests and Guest Floor Digest Is Commit-Free) while Desk Protocol Lock and Vocabulary Gates still run, with all required gates passing.
