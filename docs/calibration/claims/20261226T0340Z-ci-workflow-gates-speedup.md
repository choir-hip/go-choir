---
id: 20261226T0340Z-ci-workflow-gates-speedup
recorded: 2026-12-26T03:40Z
who: exact-web-orchestrator
kind: landing
p: 0.78
settle_by: 2026-12-27T03:00Z
evidence_source: GitHub Actions lane CI and main CI runs read with gh run view --json jobs after landing CI-1
status: open
---
After landing Lane CI-1 on main, (1) all four Nix Evaluation Gates shards complete in under 7 minutes each on GitHub Actions (down from ~18 minutes in one job), (2) a lane push whose changed paths are all classified nix_gates=false (for example mobile/AutoradioLab/*.ts, or a docs/changes/*.md that no Nix check reads; not the Nix-read documents such as docs/system-map.md, nor skills/) skips all four Nix shards, and (3) a main push reusing a green lane CI run skips Linux Root Proofs (and may also skip Autoradio Shared-Code Tests and Guest Floor Digest Is Commit-Free) while Desk Protocol Lock and Vocabulary Gates still run, with all required gates passing.
