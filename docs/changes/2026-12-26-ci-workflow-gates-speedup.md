---
date: 2026-12-26
title: CI and landing gates speedup
class: red
---
What: five changes to CI and the landing gates (plus non-deployed tooling classification for the five CI/gate scripts so this lane itself needs no host deploy or Paper VM refresh).
1. The nix evaluation checks run only when a path one of them reads changed (the classifier's `nix_gates`, true unless every changed path is one no such check reads), and then in four jobs (`scripts/gates --nix-shard k/4`). `--covered-by-lane-run` needs all four green, or its own `nix_gates=false` beside a green Landing Gates.
2. A main run that reuses a lane's run now also skips Desk Protocol Lock and Linux Root Proofs, and skips the phone's shared-code tests and the guest floor job only when that run ran them and they succeeded (`reuse_mobile`, `reuse_sbom`). Vocabulary Gates sets up Go once, cached. It still runs on every main push: the deployed epoch check requires it.
3. Node A follows the deploy in its own job, `deploy-node-a`, after a deploy that actually happened.
4. `scripts/test-node-b-host-alerts.sh` runs its 102 independent sections side by side.
5. `scripts/check-commit-trailers` (run by `scripts/gates`) refuses a `Ring-Expedite`, `Security-Effect*` or `Signed-off-by` line that a blank line cuts off from the trailer block.
6. `.github/scripts/deploy-impact-classify` classifies `scripts/ci-find-green-pr-run`, `scripts/check-commit-trailers`, `scripts/selftest-check-commit-trailers`, `scripts/selftest-gates-covered`, and `scripts/selftest-lane-run-green` as ignored CI/local/operator tooling (`deploy_needed=false`), matching `scripts/gates` and `scripts/lane-run-green`.

Why: a lane waited about 18 minutes on the nix job and 4 on Landing Gates, most of it the host-alert suite; the deploy job held for about 6 minutes of its 6 on Node A; and detached `Ring-Expedite` lines were in recent history, where the deploy cannot see them.

Proof: local only (claim 20261226T0305Z-ci-workflow-gates-speedup). The host-alert suite: 6m55s before, 2m27s after on the same Mac (8 CPUs), 945 checks passed both times, and each section also passes alone (945 in total). The classifier, workflow contract, deploy guard, nix job, run reuse, lane proof, gates runner, gates coverage, and deploy-impact-classify tests pass. The shard split of the 16 nix checks is 263, 258, 256 and 257 measured seconds against about 1,034 in one job. Not proved: any live Actions run (the four shards' wall time, a skipped nix job, a reused main run) and a staging deploy with `deploy-node-a`.

Replaced: the single `Nix Evaluation Gates` job; the Node A step inside `deploy-staging`; the serial host-alert run. Still true: the workflow's per-ref concurrency means the next main run waits until `deploy-node-a` ends; only the home deploy job and its environment lock are released sooner.

Undo: revert the three commits. `scripts/gates --nix` still runs every nix check.
