---
date: 2026-12-31
title: M3.5 Exact 3 root-base Web build and native Exact 3 Public Landing Page
class: red
---
What: Moved the Exact 3 Web static build in mobile/Autoradio3/package-web.mjs from /exact3/ to root / (with clean /pub/texture/<slug>[/v<n>] browser History URLs, /radio direct Autoradio bypass, and legacy /exact3/ path tolerance in previewAddress). Built the signed-out choir.news Public Landing Page natively inside Exact 3 (mobile/Autoradio3/landing.ts, mobile/Autoradio3/app.contract, mobile/Autoradio3/landing.test.ts) using the authentic 3-piece rough Tetramark, Rothko PaintedField cards, live in-gesture Autoradio playback, the "Your edition" prompt bar and 6 example chips backed by /api/platform/publications/ask, broadsheet story links opening directly in Exact 3's Story Viewer, and the live Exact 3 app embedded directly under #landing-desktop with seamless full-screen handoff. Gated strictly on page.platform == "web" and signed-out home state so native iOS, Android, and signed-in Web users never see the landing page. Updated scripts/publish-exact3-web to require `routes.json` `"base": "/"`, always run landing-check.mjs, and pass BASE to pre- and post-deploy theme-check.mjs; updated docs/current-architecture.md and docs/system-map.md.

Why: M3.5 replaces the legacy Svelte + Exact 2 Web shell at choir.news with clean Exact 3 at root / without /exact3/ URL prefixes, iframe double-boots, or iframe audio gesture refusals.

Proof: Verified locally via bun test mobile/Autoradio3/ (224 pass, 0 fail, including landing.test.ts L1–L7 and updated package-web.test.ts / story-cache.test.ts), check-mobile.sh across web, ios, and android, static Web build + Playwright E2E landing-check.mjs, regressions.mjs, and theme-check.mjs on chromium and webkit; lane CI 52958487645 + Exact Web 52958487677 green; published live to https://choir.news/ at 81896ccb4e and proved live across HTTP/SSR/308/404 checks plus real Chromium (1482ms cold landing, 0 errors) and WebKit (990ms cold landing, 0 errors) end-to-end flows; settled claim 20261231T1050Z-m35-exact3-root-proxy-cutover.

Replaced: The /exact3/ URL prefix in package-web.mjs, the hardcoded /exact3/ verification in scripts/publish-exact3-web, and the Svelte PublicLanding.svelte iframe wrapper for the Exact 3 root web cutover.

Undo: Run `scripts/deploy-exact-web --rollback --site exact3` to restore the previous `/exact3/` bundle immediately, and revert this commit to restore `/exact3/` scoping in package-web.mjs and remove the Web landing view from app.contract and landing.ts.
