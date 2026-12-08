# GitHub's filtered workflow-run listing returned stale runs, so the lander could not find main's CI run (2026-12-08)

Standing: governing | kind: happened | settled-by: the lander finds main's CI run for a pushed commit by head SHA on five landings in a row, with no "CI unknown" report

## Problem

On 2026-12-08 at 11:53Z the lander pushed `d2acfc30a` to main. It then
waited 300 seconds for main's CI run and reported "CI unknown ... no CI
run appeared", although the run existed from 11:53:06Z on. The lead's
wrapper then watched an old run from 2026-11-20 and reported "deploy not
green". The deploy was in fact green.

## Evidence

- These queries returned only runs from 2026-11-20 (ids 4480…), on the
  same commit pushed at 11:53Z:
  - `gh run list --branch main --workflow ci.yml`;
  - `gh run list --commit <sha>`;
  - the REST API `actions/runs?branch=main`;
  - the REST API `actions/runs?head_sha=<sha>`.
- The unfiltered REST list (`actions/runs?per_page=…`) showed CI run
  48054071820 for `d2acfc30a`, in progress and then green, with Deploy to
  Staging (Node B) a success.
- Lane runs (`--branch lane/<name>`) had been found earlier the same day.

## Belief

The cause is on GitHub's side: its filtered run index lagged or was stuck
for `main`. Every lookup that filters by branch or commit can be misled by
it. That includes `scripts/land-queue` and `scripts/land`, which take their
answer from the filtered list, as well as the lead's wrapper. Matching the
head SHA in the unfiltered list, or reading the check runs of the commit,
does not depend on that index. The lead's wrapper now does the first.

## Remaining error

- Whether the index recovers by itself is unknown.
- `scripts/land-queue` and `scripts/land` still use the filtered listing.
- A landing can therefore again be reported unknown while it is in fact
  green.
