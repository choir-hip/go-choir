---
date: 2026-12-26
title: Exact 3 Web has its own route, /exact3/
class: red
---
What: The proxy serves an installed Exact 3 build under `/exact3/` from `exact3-current` (`PROXY_EXACT3_WEB_ROOT`). `scripts/build-exact3-web` stages, builds and moves the static output under `/exact3/`; `scripts/deploy-exact-web --site exact3` installs and rolls it back.

Why: The owner wants the Exact 3 Web build live and usable beside `/` and `/exact/` without overwriting either. Its static output assumes the origin root and no route served it.

Proof: Not proved live. Locally: relocator tests (2), the relocation of a copy of an earlier static output, and the installer selftest (43 checks). The Go route test is written and not run; lane CI runs it. No browser has loaded a relocated build. Nothing is installed.

Replaced: Nothing. `/`, `/exact/` and their directories, locks and installers behave as before; the proxy also types `.webmanifest` as a manifest. The served files are separate; the origin, session cookie and server-side desktop state are shared.

Undo: `scripts/deploy-exact-web --rollback --site exact3` returns the previous build. Before a second install exists, or to take the route down, revert the commits or move `exact3-current` aside: with no build there `/exact3/` is 404.
