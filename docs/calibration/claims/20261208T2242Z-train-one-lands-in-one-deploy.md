---
id: 20261208T2242Z-train-one-lands-in-one-deploy
recorded: 2026-12-08T22:42Z
who: lead
kind: landing
p: 0.55
settle_by: 2026-12-09T23:00Z
evidence_source: lane run of lane/train1 on its rebased HEAD; land8.sh log; main CI run by head SHA; the staging deploy
status: settled
settled: 2026-12-09T01:15Z
outcome: false
evidence: lane runs 48179210747 (Nix Evaluation Gates, witness E4) and 48183137904 (Landing Gates stalled on selftest-land-timings, land-run-by-sha) were red; land-run-by-sha was dropped from the train; lane run 48190232386 on 9534fa118 green; landed by the no-local-gates path 00:35:19Z; main CI 48197365081 green, Deploy to Staging (Node B) success; staging serves 9534fa1183
brier: 0.3025
---

Train one (lane `train1`: land-run-by-sha, the two service VM proof
script fixes, B1 restic alike, A3 notice-behind, A4 the watch's bind;
17 commits, trailers kept) has a green lane run, lands on one lander
attempt, and deploys green in one deploy.

False if the lane run is red (even if a bisected train then lands), the
lander sets it aside, or the deploy is not green.
