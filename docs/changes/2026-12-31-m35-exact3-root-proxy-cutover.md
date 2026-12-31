---
date: 2026-12-31
title: M3.5 Go proxy and deploy cutover to root Exact 3 at choir.news
class: red
---
What: Enabled atomic, zero-downtime root serving of Exact 3 at choir.news
driven purely by the installed exact3-current bundle's routes.json "base"
field (no feature switch). Added exactWebBase, openExactRootWeb, and
serveExactRoot in internal/proxy/exact_web.go; when Exact3WebRoot holds a
routes.json with "base": "/", HandleComputerSurface serves Exact 3 directly at
/ for both signed-out and signed-in callers (without dialing the guest VM,
while keeping API key scope enforcement), HandlePublicTexturePage serves Exact
3 shell.html with SSR head and noscript on /pub/texture/<slug>[/v<n>] (200
shell_only on signed-in 404 so private publications resolve via authenticated
API), and HandleExact3Web issues 308 Permanent Redirect from /exact3 and
/exact3/<rest> to / and /<rest> preserving query strings. When Exact3WebRoot
holds a legacy "/exact3/" build, all routes behave identically to before.
Updated scripts/deploy-exact-web (--site exact3 accepts base "/" or
"/exact3/", validates uncommented `<base href="...">` tags, probes dynamically
from routes.json base, and requires /exact3/ 308 redirect to / on root builds,
including rollback across bases). `scripts/publish-exact3-web` and the Exact 3
Web root bundle + browser harnesses cut over together in Part B.

Why: M3.5 replaces the Svelte shell and /exact3/ preview path at choir.news
with clean Exact 3 at the site root without mid-deploy breakage and with
1-second rollback via scripts/deploy-exact-web --rollback --site exact3.

Proof: Local uncached race-enabled tests (`go test -race -count=1
./internal/proxy/...`, including control-character/backslash open-redirect and
escaped `%3F`/`%23` redirect tests), `python3 scripts/deploy-exact-web
--selftest`, `scripts/check-entries`, `scripts/check-doc-standing`, and
`scripts/check-guest-security-epoch`. CI, staging deploy, and live cutover
remain open under claim 20261231T1050Z-m35-exact3-root-proxy-cutover.

Replaced: Unconditional Svelte platform shell / guest-VM surface at / and
fixed "/exact3/" base assumption in HandleExact3Web, HandlePublicTexturePage,
HandleComputerSurface, and scripts/deploy-exact-web.

Undo: Run `scripts/deploy-exact-web --rollback --site exact3` to swap
exact3-current back to a base "/exact3/" bundle in one second with no proxy
restart, and revert this commit to remove root Exact 3 proxy support.
