---
id: 20261231T1050Z-m35-exact3-root-proxy-cutover
recorded: 2026-12-31T10:50Z
who: builder
kind: landing
p: 0.85
settle_by: 2027-01-02T10:50Z
evidence_source: GitHub Actions CI green on main, staging deploy to Node B with scripts/check-live-paper-health exit 0, and live verification that legacy /exact3/ stays healthy before root bundle swap and cuts over atomically with 308 redirect once a base="/" Exact 3 bundle is deployed
status: settled
settled: 2026-12-31T12:04Z
outcome: true
evidence: Lane CI 52953688773 (Part A b9c12cf770) and 52958487645 (Part B 81896ccb4e) green; main 52955710804 passed Go Vet+Test+Build, Deploy to Staging (Node B), Accept Differential SBOMs, and Node A follows the deploy (unrelated Publish Rolling Flake FlakeHub push failed); scripts/check-live-paper-health exited 0 before and after cutover; scripts/publish-exact3-web swapped 81896ccb4e live at https://choir.news/ with GET / 200 (<base href="/">), GET /pub/texture/<slug> 200 SSR+shell, GET /pub/texture/missing 404, GET /exact3/ 308 -> /, GET /exact3/%09/evil.com 404, live Chromium (1482ms) and WebKit (990ms) E2E + live WebKit theme-check PASS, exact3-previous preserved for 1s rollback (F21 verified)
brier: 0.0225
---
All required GitHub Actions CI jobs pass on main, staging deploys cleanly on
Node B with zero regression while exact3-current still carries base "/exact3/",
scripts/check-live-paper-health exits 0, and swapping in a base "/" Exact 3
bundle atomically serves Exact 3 at / and /pub/texture/* while redirecting
/exact3/* with 308 and rolling back cleanly via scripts/deploy-exact-web
--rollback --site exact3.
