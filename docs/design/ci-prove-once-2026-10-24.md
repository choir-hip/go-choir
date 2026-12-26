# CI prove once: a green pull-request run is the verdict for the identical commit (C3 design, 2026-10-24)

Station: CI0, slice C3 (docs/definitions/ci-test-cooptimization-2026-10-24.md).
Mutation class: red (it decides whether a deploy may proceed). Status: design
for FP0 review; the implementation lands behind a switch that is OFF.
Review tier: 1 (one seat, Devin), additive, one-act rollback.

## What it buys

Today a change is tested twice: once by the pre-land mirror (light, no
agentcore or store), once on main by the full run, where a failure costs a
fix-forward cycle (W2, 2026-10-24). With this change the pull-request run is
the pre-land gate, run in parallel with review, and the main push of the
exact commit that run passed does not run the Go test lanes again. Main push
to deploy becomes the Node B prebuild floor (about 8 min) instead of the
test lanes plus the floor.

## The rule (what "identical" means, and why it needs no new trust)

A main push of commit `AFTER` may reuse a pull-request run `R` only if all of:

1. `R` is a completed, successful `pull_request` run of `ci.yml` whose
   `head_sha` is `T`, where `T` is `AFTER` or one of its last 50 ancestors
   (the newest such commit is taken). Exactly one green run of `T` exists;
   two make it ambiguous and count for nothing. FP0 lands the reviewed PR
   head as is (fast-forward), so `T` is that head, and the docs commits that
   follow a landing (the ledger commits) are ancestors-to-descendants of it.
2. The tree `R` tested is `T`'s tree. `R` checked out GitHub's merge of `T`
   into the base at run time (`pull_requests[0].base.sha`, one pull request).
   That merge has `T`'s tree when the base is an ancestor of `T`: the rule is
   `compare/<base>...T` reports `ahead` or `identical`. If main moved and `T`
   was not rebased onto it the compare reports `diverged` and nothing is
   reused.
3. What changed from `T` to `AFTER` touches no Go or CI path. The compare
   API lists the changed files (`T` must be an ancestor, status `ahead`, under
   300 files and 250 commits, renames counted by both names) and the existing
   classifier (`.github/scripts/ci-impact-classify`) must report `go=false`,
   `ci=false` and `high_risk_race=false` for them. This is the predicate that
   already lets a docs-only push skip the Go lanes on main; reuse adds no
   new notion of "irrelevant".
4. `R` tested what main would test: its jobs list is complete (`total_count`
   equals the jobs returned) and holds `success` for exactly 8 distinct
   `Go Test (race, non-runtime shard *)`, 8 distinct
   `Go Test (race, agentcore/textureowner shard *)`, the scale lane,
   `Go Vet + Build` and `Go Vet + Test + Build` (check). A PR that edits
   `ci.yml` to drop a lane, or a run that was not under -race, fails here.
   On a pull request the plan selects the race matrices always when Go is
   selected (today only high-risk paths do and main samples 5%), so the gate
   is at least as strict as any main run.

Everything else about main stays: doccheck, heresy, v1-inventory, the repo
gates, build-frontend, deploy-impact, the prebuild and the deploy run on the
main push as today. Only these jobs are skipped on reuse: go-vet-build,
go-test, go-test-runtime, go-test-scale. `check` still runs and still
requires them: a skipped lane passes `check` only with the reuse record.

Why this adds no trust beyond today: a docs-only push already skips the Go
lanes on main because the classifier says no Go-relevant path changed. Reuse
extends that to "the Go-relevant tree is the one a green run tested", with the
run named and checkable.

**Update 2026-12-26.** Since then `linux-root-proofs` also skips on a reuse, and
`autoradio-shared-tests`, `guest-floor-commit-free` and `boot-prune-unit` skip
when the named run ran them, they succeeded and nothing changed since selects
them. `desk-protocol` still runs, with its lock checks against live staging; only
its contract-test and fuzz steps skip, on the condition that skips the Go jobs
(see [the change entry](../changes/2026-12-26-ci-desk-protocol-pure-head-reuse.md)).

## How it fails closed

The new step lives in `plan` (after classify) and runs only when the switch is
on and the event is a push to main. Its only output that can skip work is
`reuse_pr_run=<id>`; every other outcome sets it empty and the lanes run:

- any `gh api` error, timeout, rate limit, empty or unparseable answer;
- more than one candidate run (take none: ambiguity runs the tests);
- a rule above failing or not decidable;
- the switch off, the event not a push to main, `AFTER` not on main.

`check` re-derives nothing it cannot see: it requires, for each Go lane,
either `success`, or `skipped` together with `plan.outputs.reuse_pr_run`
non-empty and `plan.outputs.go == true`. A skipped lane with an empty reuse
output fails `check` with the lane named (today `require_success` already
fails a skipped selected lane; the exception is the only new branch). The
reuse record (run id, URL, head sha, base sha, job counts) is printed in
`plan` and in `check`'s log and written to the step summary.

The workflow contract test pins: the switch default is `false`; the lanes'
`if` carries the reuse condition and nothing else new; `check` keeps its
`needs` and fails on a skipped lane without the reuse output; the script
exits non-zero only on usage errors and prints an empty reuse id on every
unprovable case. The script has a fake-`gh` test over each failure above.

## The switch

`env.CI_REUSE_GREEN_PR_RUN` at the top of `ci.yml`, value `'false'`. Turning
it on is a one-line commit that FP0 makes after the draft pull-request runs
show the PR gate's timing and one landing shows the record. It is a constant in
the file (reviewed, visible in the run), not a repository variable.

## Rollback

Set the constant to `'false'` (or revert the commit): every main push runs the
Go lanes again, no state to clean. Nothing is written to GitHub.

## Residuals and risks

- The PR run must finish before landing, or the push finds none and runs the
  tests (safe, slow). FP0's landing procedure should wait on `gh pr checks`.
- A landing that is not a fast-forward of the reviewed head (a squash, a
  rebase) changes the sha; it finds no run and tests. Land the head.
- The run list is the latest 100 completed `ci.yml` pull-request runs; an
  older green run is not found (safe: tests run).
- The PR run costs runner minutes the mirror did not; the 20-slot account
  limit is shared with main runs. PR runs cancel superseded runs (their own
  concurrency), main runs queue.
- A PR that edits `ci.yml` to skip lanes is caught by rule 3 (job counts).
- GitHub's merge ref can be recomputed after the run when main moves; the rule
  uses the run's recorded base sha, not the live ref.

## The landing procedure this assumes (FP0)

1. Push the lane to a branch and open a pull request against main (draft is
   fine). The pull-request run is the pre-land gate; it replaces the light
   mirror's CI role. Run it in parallel with review.
2. Rebase the lane onto the current `origin/main` before the final run, so
   the run's merge is the head's own tree (rule 2). A rebase after a green run
   makes a new head sha and needs a new run.
3. When `gh pr checks <n>` shows `Go Vet + Test + Build` green, land the PR
   head as is: `git push origin <head sha>:main` (fast-forward, no squash, no
   new commit on top). Docs-only ledger commits that follow are fine (rule 3).
4. The main run's plan prints the reuse record in its step summary
   (`reuse_note`). With the switch off it prints nothing and runs the tests.
5. A red pull-request run is not landed; a red main run after a green gate is
   a finding to count (the track's third acceptance line).

Dispatch and rerun are not used: a rerun reuses the same run id and attempt
and is not a new proof.

**Update 2026-11-05.** The `CI_REUSE_GREEN_PR_RUN` switch is retired: prove-once is the CI default (no switch, per the owner's 2026-11-03 no-switches rule). The registry entry was deleted when its grandfather date passed; Devin reviewed the flip.

**Update 2026-12-24: a docs-like tail.** A push is planned against the live
staging commit, so a test-only commit, which deploys nothing, stays in every
later push's change set: the docs push of run 51493232115 ran the whole Go
tree again (160.7 runner minutes) although run 51490373107 had tested the
commit under it. When the rules above find nothing, a push also reuses a
finished, successful `push` run (main, `lane/**`, `land-verify/**`) of an
ancestor `T` if every path changed from `T` to the pushed commit, renames by
both names, is docs-like by `.github/scripts/ci-docs-like-paths`, the classifier
reports `go`, `ci` and `high_risk_race` false for them, and `T`'s run holds
every job `.github/ci-required-jobs` names for `always` and `go`. A run that
skipped the Go jobs (it reused another) is passed over for an older one. The
walk stops at the first ancestor with a change that is not docs-like, at 20
ancestors, or at any answer it cannot read. It replaces "a lane run of an
ancestor is never extended": the run is pinned to a commit sha in the pushed
commit's history, whatever its branch does later. What still has to deploy
still deploys: deploy-impact diffs from the deployed commit and is unchanged.

**A red run vetoes reuse** (both rules). Every run of the pushed commit, of the
tested commit and of every commit between them (the compare's own list, at most
30) is read. A required job that failed or timed out, in any attempt, means the
tests run. A cancelled or superseded run with no failed job does not count; the
aggregate check is ignored in a cancelled run, where it reports failure with
nothing failed (run 51523723387). An answer that cannot be read in full counts
as red. So a commit whose own push failed makes every later push that walks
over it run the tests, until a newer commit is tested. A job that GitHub ends
as `cancelled` at its time limit is not told apart from a superseded one.

**What this does not prove.** Some Go tests read docs-like files, so a docs-only
change can break one, and it stays unseen until the next code change runs the
tests: `internal/appids/appids_test.go:96` and
`internal/platform/attribution_writer_test.go:512` read files under `docs/`,
`cmd/choir/precommit_test.go:155` the calibration ledger,
`skills/throughline/check/main_test.go:137` the goal files, and
`internal/platform/receipt_indexes_test.go:228`,
`internal/vmrecords/vmrecords_test.go:324` and
`internal/agentcore/api_autoradio_sheet_test.go:1214` scan `scripts/`. A
docs-only push over tested code already skipped the Go lanes when the live
commit was current; the new rule extends the same gap to a tail behind it.

**Caches.** A main push that reuses a run writes no Go build cache for the lanes
it skips: see
[main writes no race build cache](../problems/main-writes-no-go-race-cache-for-lanes-2026-12-24.md).
