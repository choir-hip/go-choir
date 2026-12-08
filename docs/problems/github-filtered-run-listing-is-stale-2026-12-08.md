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
it. That included `scripts/land-queue`, `scripts/land` and
`scripts/lane-run-green`, which took their answer from the filtered list, as
well as the lead's wrapper. Matching the head SHA in the unfiltered list does
not depend on that index (it showed the run within seconds of the push on
the day). All four lookups now go through one helper,
`scripts/gh-run-for-sha`, which reads only the unfiltered list (up to three
pages) and matches the SHA, workflow name, event and branch itself; gh
failing is "unknown" (exit 2), never "no run" (exit 1). The check runs API
was not chosen: the code needs the run id, its branch and event, and its
jobs by run id, which the run list already gives. Change entry:
`docs/changes/2026-12-08-land-finds-runs-by-sha-in-the-unfiltered-list.md`.

## Remaining error

- Whether the filtered index recovers by itself is unknown.
- The unfiltered list is the one thing the lookups now trust. If it also
  lagged, a run would still be missed (a docs-only push, with no run, is
  told apart from that only by the changed paths, as before).
- The helper is proved against recorded listings and fakes, not yet against
  a landing on staging. The settle-by test stands: five landings in a row
  with no "CI unknown" report.
