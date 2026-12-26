---
date: 2026-12-26
title: CI and landing gates speedup
class: red
---
What: five changes to CI and the landing gates (plus non-deployed tooling classification for the five CI/gate scripts so this lane itself needs no host deploy or Paper VM refresh).
1. The nix evaluation checks run only when a path one of them reads changed (the classifier's `nix_gates`, true unless every changed path is one no such check reads), and then in four jobs (`scripts/gates --nix-shard k/4`). `--covered-by-lane-run` needs all four green, or its own `nix_gates=false` beside a green Landing Gates.
2. A main run that reuses a lane's run now also skips up to three more jobs: Linux Root Proofs, and, only when that run ran them, they succeeded and the change since selects nothing for them, Autoradio Shared-Code Tests and Guest Floor Digest Is Commit-Free (`reuse_mobile`, `reuse_sbom`). Desk Protocol Lock is never reused: it judges the lock history against live staging, which the lane's run did not read (later narrowed: [its pure-HEAD tests and fuzz now skip on a reuse](2026-12-26-ci-desk-protocol-pure-head-reuse.md)). On a lane or candidate push with no planned base it compares with `origin/main`, never with the push's before-SHA. Vocabulary Gates sets up Go once, cached. It still runs on every main push: the deployed epoch check requires it.
3. Node A follows the deploy in its own job, `deploy-node-a`, after a deploy that actually happened.
4. `scripts/test-node-b-host-alerts.sh` runs its 102 independent sections side by side (section claims use Bash `set -C` `O_CREAT|O_EXCL` files rather than `mkdir`, avoiding Ubuntu 26.04 `uutils coreutils 0.8.0` exiting 0 on `EEXIST` under contention, `uutils/coreutils#13970`).
5. `scripts/check-commit-trailers` (run by `scripts/gates`) refuses a `Ring-Expedite`, `Security-Effect*` or `Signed-off-by` line outside the trailer block: cut off by a blank line, glued onto the subject paragraph, or above prose in the last paragraph.
6. `.github/scripts/deploy-impact-classify` classifies `scripts/ci-find-green-pr-run`, `scripts/check-commit-trailers`, `scripts/selftest-check-commit-trailers`, `scripts/selftest-gates-covered`, and `scripts/selftest-lane-run-green` as ignored CI/local/operator tooling (`deploy_needed=false`), matching `scripts/gates` and `scripts/lane-run-green`.

Why: a lane waited about 18 minutes on the nix job and 4 on Landing Gates, most of it the host-alert suite; the deploy job held for about 6 minutes of its 6 on Node A; and detached `Ring-Expedite` lines were in recent history, where the deploy cannot see them.

Proof: local only (claim 20261226T0340Z-ci-workflow-gates-speedup). The host-alert suite: 6m55s before, 2m27s after on the same Mac (8 CPUs), 945 checks passed both times, and each section also passes alone (945 in total). The classifier, workflow contract, deploy guard, nix job, run reuse, lane proof, gates runner, gates coverage, and deploy-impact-classify tests pass. The shard split of the 16 nix checks is 263, 258, 256 and 257 measured seconds against about 1,034 in one job. Not proved: any live Actions run (the four shards' wall time, a skipped nix job, a reused main run) and a staging deploy with `deploy-node-a`.

Replaced: the single `Nix Evaluation Gates` job; the Node A step inside `deploy-staging`; the serial host-alert run. Still true: the workflow's per-ref concurrency means the next main run waits until `deploy-node-a` ends; only the home deploy job and its environment lock are released sooner.

Undo: this covers four commits. Revert the workflow, gates and alerts changes but keep the `deploy-impact-classify` ignore entries (added by the third commit, `ci,deploy: classify CI gate and trailer scripts as non-deployed tooling`): if staging has moved past CI-1, that avoids forcing a conservative host deploy and Paper VM refresh. Reverting all four commits also removes those entries, so the revert itself then deploys and refreshes. `scripts/gates --nix` still runs every nix check.
