---
id: 20261231T1525Z-nodeb-deploy-smoke-exact3-root
recorded: 2026-12-31T15:25Z
who: builder
kind: landing
p: 0.9
settle_by: 2027-01-02T15:25Z
evidence_source: GitHub Actions CI run on main passes Deploy to Staging (Node B) past the public frontend asset graph smoke test with root Exact 3 active at https://choir.news/ and Node A follows the deploy
status: open
---
Updating .github/scripts/node-b-ci-deploy to recognize root Exact 3
(exact3-current/routes.json base == "/") in the public frontend asset graph
smoke test unblocks Deploy to Staging (Node B) and Node A follow-up deploys
without breaking legacy Svelte rollback verification.
