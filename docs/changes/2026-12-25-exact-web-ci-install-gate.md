---
date: 2026-12-25
title: Node B CI gate accepts a narrow exactweb verb to install /exact/ builds (Phase 1)
class: red
---
What: added the `exactweb` verb to `scripts/node-b-ci-gate` and its root-side
installer `.github/scripts/node-b-ci-exactweb` (Phase 1 of item C3), alongside
the existing `.github/workflows/exact-web.yml` build workflow (`6ac796c8f`,
GitHub Actions run `51717812184` green in 4m18s). The workflow stays build-only
until Node B deploys the new gate verb; Phase 2 enables the upload step once the
verb is live on Node B.

Why: `/exact/` is installed by hand via `scripts/deploy-exact-web`, so it can
lag `main`. Installing through the existing forced-command `choir-deploy` gate
avoids giving CI a shell or root access while reusing `check_freeze`,
`origin/main` ancestry, `check_floor`, `epoch_gate`, and the `/opt/go-choir`
lock. The verb accepts only `DEPLOY_COMMIT`, `FILE_COUNT` (1..10000),
`TOTAL_BYTES` (1..67108864), `SHELL_SHA` (64 hex), and `ROUTES_SHA` (64 hex),
bounds stdin (headers + slack, capped at 100 MiB), extracts strictly through
Python 3 `tarfile.open(..., mode="r:")` (refusing compressed magics, GNU/PAX
sparse metadata, symlinks, hard links, special entries, path traversal,
duplicate/colliding paths, and member counts beyond `FILE_COUNT + 2000`),
verifies exact `FILE_COUNT`/`TOTAL_BYTES`, `shell.html` and `index.html` base
href, `SHELL_SHA`, `ROUTES_SHA`, and every `routes.json` `.files` entry is a
non-empty string naming a present file, closes lock fd 9 in `epoch_gate`, writes
the post-swap manifest summary from Python (no `pipefail` `sort | head` SIGPIPE;
malformed PAX/sparse `ValueError`/`IndexError`/`OSError`/`UnicodeError` are
converted to `refused:` lines rather than tracebacks, and all lock-held git
commands in `scripts/node-b-ci-gate` close fd 9),
takes `/var/www/go-choir/.exact-lock`, swaps only `exact-current`/`exact-previous`
(compatible with `scripts/deploy-exact-web --rollback`), never advances
`ci-gate-floor`, never touches `frontend-current`, and restarts no service.

Proof: built and tested locally; not yet deployed on Node B or passed by both
RED seats. `.github/scripts/node-b-ci-gate-test` (including section 12 tests for
valid installs, gzip refusal, well-formed PAX 0.1 sparse refusal, old GNU sparse
type `S` refusal, global PAX sparse metadata refusal, malformed PAX sparse map
clean refusal with no traceback, full-dist path-traversal refusal with no escape,
`routes.json` wrong-base/non-string/empty-string/absent/non-object/missing-`files`
refusals, `deploy-exact-web --rollback` compatibility, and gate-level
lock/epoch/no-advance checks), `.github/scripts/node-b-ci-gate-epoch-test`, `ci-workflow-deploy-guard-test`,
`ci-nix-job-contract-test`, `ci-workflow-contract-test`,
`deploy-workflow-contract-test`, `deploy-impact-classify-test`, and
`scripts/deploy-exact-web --selftest` (40/40) all passed.

Replaced: manual-only install path (Phase 1 adds the server-side gate beside
`scripts/deploy-exact-web`, which remains available for rollback and manual use).

Undo: revert the commit (the gate falls back to `receipt`, `prebuild`, and
`deploy` only; `exact-current` is untouched).
