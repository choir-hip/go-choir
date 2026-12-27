---
id: 20261227T0247Z-go-module-upgrades-lane
recorded: 2026-12-27T02:47Z
who: implementation sub-agent
kind: landing
p: 0.7
settle_by: 2026-12-31T00:00Z
evidence_source: the lane CI run or integration CI run of the commit carrying the grouped Go module updates, read from the GitHub Actions job log, plus targeted package test results named in the change entry
status: open
---
On that CI run for the grouped update commits: (1) all updated modules
compile under Go 1.27.5 with the existing go directive/toolchain left to the
compiler worker and without modifying go-json-experiment/json v1.27.2;
(2) the chromedp v0.25 shot migration compiles and the shot package tests
(including the browser E2E when a browser and ffmpeg are present) pass; (3)
the webauthn v0.18.2 typed-extension compatibility fix passes the auth passkey
PRF and ceremony tests; (4) the go-diff rebase regression and db/sqlite/jwt/
pgx targeted tests pass; (5) the only remaining module deferrals are yaegi
v2, yaml major v4, the newer modernc transitive versions pinned by sqlite,
and the compiler worker's Go toolchain/JSON/Nix hash work; (6) final Nix
vendorHash is recomputed on the merged tree. Failure of any of these makes the
claim false or partial with the failing module named from CI.
