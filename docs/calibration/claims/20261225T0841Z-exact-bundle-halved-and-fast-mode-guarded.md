---
id: 20261225T0841Z-exact-bundle-halved-and-fast-mode-guarded
recorded: 2026-12-25T08:41Z
who: claude
kind: landing
p: 0.75
settle_by: 2026-12-27T18:00Z
evidence_source: the app.plan and app JS byte counts served by https://choir.news/exact after the deploy that carries this commit, with that deploy's CI run on main
status: open
---
Once this change lands and deploys, the CI run on main for it is green on its
first attempt, and the served Exact Web `app.plan` is under 2,800,000 bytes and
the served app JS under 3,400,000 bytes (from 4,609,044 and 4,106,663 at
309822791).
