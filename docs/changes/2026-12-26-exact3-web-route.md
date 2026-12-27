---
date: 2026-12-26
title: Exact 3 Web has its own route, /exact3/
class: red
---
What: The proxy serves an installed Exact 3 build under `/exact3/` from `exact3-current` (`PROXY_EXACT3_WEB_ROOT`). `scripts/build-exact3-web` stages, builds and moves the static output under `/exact3/`; `scripts/deploy-exact-web --site exact3` installs and rolls it back. At relocation, `/exact3/` widens only its own `frame-src` meta from the build's preview origins to add `'self'`, `https:` and `blob:` so HTTPS source pages and local/same-origin PDF or document frames can load there; missing, duplicate, wildcard or `http`-only frame policies refuse relocation. All other CSP directives, sandbox attributes, and `/` and `/exact/` stay unchanged.

Why: The owner wants the Exact 3 Web build live and usable beside `/` and `/exact/` without overwriting either. Its static output assumes the origin root and no route served it.

Proof: Not proved. Run locally by the implementer: relocator tests (2, now including CSP scope/refusal), the sandbox stage pin for source/document/mail frames, the relocation of a copy of an earlier static output, and the installer selftest (43 checks). Missing: the Go route and relocation-independence test (written, not run), lane CI (not run), an Exact build through `scripts/build-exact3-web`, a browser load of a relocated build, and an install. No CI workflow runs `mobile/exact3-web/relocate.test.ts`. The change is red class; two review seats are running.

Replaced: Nothing. `/`, `/exact/` and their directories, locks and installers behave as before; the proxy also types `.webmanifest` as a manifest. The served files are separate; the origin, session cookie and server-side desktop state are shared.

Undo: `scripts/deploy-exact-web --rollback --site exact3` returns the previous build. Before a second install exists, or to take the route down, revert the commits or move `exact3-current` aside: with no build there `/exact3/` is 404.
