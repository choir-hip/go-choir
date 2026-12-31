---
date: 2026-12-31
title: Support root Exact 3 in Node B staging deploy public asset smoke test
class: red
---
What: Updated `.github/scripts/node-b-ci-deploy` so the public frontend asset
graph smoke test checks `/var/www/go-choir/exact3-current/routes.json` for
`"base": "/"`. When root Exact 3 is active, it verifies the served Exact 3 JS
asset from `https://choir.news/` against `exact3-current`/`exact3-previous`
and Caddy (`200`), verifies `/exact3/` returns `308` with `Location: /`, and
still verifies `$DEPLOY_COMMIT` in `/var/www/go-choir/frontend-current` when
`DEPLOY_FRONTEND=true`. When rolled back to `"/exact3/"`, the legacy Svelte
`/assets/*.js` public index smoke test runs unchanged. Added contract checks
to `.github/scripts/deploy-workflow-contract-test`.

Why: After the M3.5 root cutover switched `https://choir.news/` from Svelte
(`/assets/*.js`) to Exact 3 (`/exact-app.*.js`), `Deploy to Staging (Node B)`
failed at the smoke test with `Could not find served frontend JS asset in
public index` (`52976197674`), blocking deploy receipts and Node A follow-up.

Proof: Local `bash -n .github/scripts/node-b-ci-deploy`,
`.github/scripts/deploy-workflow-contract-test`,
`.github/scripts/node-b-ci-gate-test`, `scripts/check-entries`,
`scripts/check-doc-standing`, and `scripts/check-guest-security-epoch`. Live
Node B deploy proof tracked under claim
20261231T1525Z-nodeb-deploy-smoke-exact3-root.

Replaced: Unconditional Svelte `/assets/*.js` grep on `https://choir.news/` in
`.github/scripts/node-b-ci-deploy`.

Undo: Revert this commit to restore the Svelte-only public index smoke test.
