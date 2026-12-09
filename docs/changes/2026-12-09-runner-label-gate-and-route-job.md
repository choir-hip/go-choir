---
date: 2026-12-09
title: a runner label gate and a route job for a future self-hosted runner
class: orange
---
What: `scripts/check-runner-labels` (run by `scripts/gates`, with a selftest of eleven fixtures) fails on `pull_request_target`, on a self-hosted label (`self-hosted`, `choir`) in a workflow that runs on `pull_request` unless it comes through the route job with a push guard, on a deploy job with a self-hosted or routed label, and on a route job that is not hosted. `.github/workflows/ci.yml` gains a `route` job (hosted, no dependencies) whose `labels` output is always `["ubuntu-latest"]`. No job reads it yet: moving a job to `fromJSON(needs.route.outputs.labels)` would fail every job at once on a mistake, and GitHub's runner docs show no `fromJSON` example, so that step waits for a hosted run to prove it. The route job is not in `.github/ci-required-jobs` (it is not a gate a landing needs) nor in `check`'s needs; the required-jobs, find-green-pr-run and land fixtures list no all-jobs set that it breaks (tests below).
Why: the planned builder service VM became a self-hosted, ephemeral, JIT runner for trusted pushes only (docs/design/self-hosted-runner-2026-12-09.md); the gates come before any runner is registered. Nothing is registered by this change.
Proof: not proved on CI. Local: `scripts/check-runner-labels --selftest` and the run on today's workflows pass; see the commit report for the planner tests run.
Replaced: nothing.
Undo: revert the commit; the route job and the gate go together, and nothing depends on either.
