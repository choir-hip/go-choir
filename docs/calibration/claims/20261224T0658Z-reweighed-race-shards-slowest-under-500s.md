---
id: 20261224T0658Z-reweighed-race-shards-slowest-under-500s
recorded: 2026-12-24T06:58Z
who: sonnet-5.6 builder, lane ci-balance
kind: landing
p: 0.65
settle_by: 2026-12-27T00:00Z
evidence_source: GitHub Actions job times of a ci.yml run, read with gh api repos/{owner}/{repo}/actions/runs/<id>/jobs
status: open
---
In the first ci.yml run that starts after this claim is on main and runs all
sixteen race shards with the new weights, the slowest "Go Test (race, ...)" job
takes at most 500 s from started_at to completed_at. True if so, false if any
takes longer. Before: 618 s in run 51519253933 and 734 s in run 51493232115.
The main risk is a cold build cache, which added 100 to 200 s a job in run
51510688926.
