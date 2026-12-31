---
date: 2026-12-31
title: Public /contact page for Choir entity contact information
class: orange
---
What: Added `frontend/public/legal/contact.md` with Choir Harmonic Intelligence Platform, Inc.'s public contact details (contact name, email, phone number, mailing address, and related policy links) and wired `/contact` into both Exact 3 (`mobile/Autoradio3/policy-data.mjs`, `mobile/Autoradio3/app.contract`, `mobile/Autoradio3/package-web.mjs`) and the legacy Svelte legal reader (`frontend/src/lib/LegalDocument.svelte`, `frontend/src/App.svelte`, `frontend/src/lib/PublicLanding.svelte`), linked from the policy navigation bar and the front-page footer (`Privacy · Terms · Contact`).

Why: Google Play Console's "News and magazine apps" declaration requires a public website URL displaying clear, accessible contact information (email/phone) for the developer account's legal entity (Choir Harmonic Intelligence Platform, Inc.).

Proof: Verified via `bun test mobile/Autoradio3/`, `mobile/Autoradio3/check-mobile.sh` (web, ios, android), `go test ./internal/proxy -run TestExact3WebRootServing`, static Exact 3 Web build with Playwright E2E `landing-check.mjs`, `regressions.mjs`, and `theme-check.mjs` (Chromium and WebKit), plus live verification on `https://choir.news/contact` after publish.

Replaced: None (extends the existing `/privacy`, `/terms`, and `/support` bundled policy pages).

Undo: Revert this commit and re-run `scripts/publish-exact3-web` to remove `/contact` from the live Exact 3 Web bundle.
