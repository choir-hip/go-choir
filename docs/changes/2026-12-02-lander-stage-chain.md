---
date: 2026-12-02
title: scripts/land-queue stages what the Actions verify judges by
class: red
---
What: `scripts/land-queue` runs `land` from its own stage directory, where `land` looked for the required-jobs program, its table and the classifier beside itself and in `../.github`, found nothing, silently copied nothing, and then reported the missing table as "different" after the candidate run had finished: every landing through the queue was refused. `scripts/land-stage.sh` now states one layout rule (a flat stage holds the scripts, `ci-required-jobs`, `ci-required-jobs.tsv`, `ci/ci-impact-classify`, `ci/ci-docs-like-paths`; a checkout holds them as `scripts/<name>` and `.github/...`) and one function that copies either layout, used by both scripts. With the Actions verify, `land` refuses at its start (`refused reason=stage`) naming any of the four files its stage lacks, before any push; the table comparison against the landed tree moved from after the candidate run to the start of each verify (it needs only HEAD), so a drift is found in seconds, not after 11 minutes.
Why: the first real landing through the queue (candidate run 46758940296) was refused after its run was green.
Proof: `scripts/land.test.sh` runs the real chain (queue stage, land stage, fake gh): a green run lands, a landed tree with another table is refused before any gh call, and each of the four files removed gives the start-time refusal through `land` and through `land-queue`; the same tests fail against the previous `land` and `land-queue`.
Replaced: silent `cp ... || true` for files the Actions verify needs.
Undo: revert this commit; land with `--verify vm` or `--local` meanwhile.
