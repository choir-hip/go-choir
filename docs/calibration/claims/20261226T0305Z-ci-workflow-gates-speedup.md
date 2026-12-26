---
id: 20261226T0305Z-ci-workflow-gates-speedup
recorded: 2026-12-26T03:05Z
who: exact-web-orchestrator
kind: landing
p: 0.78
settle_by: 2026-12-27T03:00Z
evidence_source: GitHub Actions lane CI and main CI runs read with gh run view --json jobs after landing CI-1
status: open
---
After landing Lane CI-1 on main, (1) all four Nix Evaluation Gates shards complete in under 7 minutes each on GitHub Actions (down from ~18 minutes in one job), (2) a mobile-only or docs-only lane push skips all four Nix shards (nix_gates=false), and (3) a main push reusing a green lane CI run skips Desk Protocol Lock and Linux Root Proofs with all required gates passing.
