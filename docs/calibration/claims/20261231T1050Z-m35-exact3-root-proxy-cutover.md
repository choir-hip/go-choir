---
id: 20261231T1050Z-m35-exact3-root-proxy-cutover
recorded: 2026-12-31T10:50Z
who: builder
kind: landing
p: 0.85
settle_by: 2027-01-02T10:50Z
evidence_source: GitHub Actions CI green on main, staging deploy to Node B with scripts/check-live-paper-health exit 0, and live verification that legacy /exact3/ stays healthy before root bundle swap and cuts over atomically with 308 redirect once a base="/" Exact 3 bundle is deployed
status: open
---
All required GitHub Actions CI jobs pass on main, staging deploys cleanly on
Node B with zero regression while exact3-current still carries base "/exact3/",
scripts/check-live-paper-health exits 0, and swapping in a base "/" Exact 3
bundle atomically serves Exact 3 at / and /pub/texture/* while redirecting
/exact3/* with 308 and rolling back cleanly via scripts/deploy-exact-web
--rollback --site exact3.
