---
date: 2026-12-31
title: Direct Copy link in Story menu sheet and Simplex search clear button
class: orange
---
What: Added a direct `Copy link` button (`reader-menu-copy-link` / `menuCopyLink`) inside the Story Viewer `···` action sheet (`mobile/Autoradio3/app.contract`) right beside `Share` so users can copy the pinned story permalink in one tap without opening a second sheet, while preserving the in-app Share sheet (`Copy link`, `Copy content`, `Share…`). Updated the Simplex menu search bar (`launcher-clear` / `clearLauncher`) so the `×` clear button shows whenever the search bar has text or focus (`launcherQuery != "" || searchChosen`) with fixed `44×44` `flex-shrink=0` geometry, and tapping `×` clears the query, clears `searchChosen`, and moves focus to `menu-done` so the mobile keyboard dismisses and reveals the full Simplex menu grid and dock again.

Why: Owner requested both UX fixes before building and publishing Google Play v1.3.0 to production.

Proof: Verified cross-platform contract compilation (`check-mobile.sh` across `web`, `ios`, and `android`), `bun test mobile/Autoradio3/`, static Web `regressions.mjs` (verifying `reader-menu-copy-link` copies the pinned revision URL and closes the menu sheet), and `theme-check.mjs` across Chromium and WebKit (verifying `launcher-clear` clears search, dismisses search focus, and reveals `launcher-grid`).

Replaced: Re-focusing `app-search` on `clearLauncher` (which kept the mobile keyboard up and hid the Simplex dock) and requiring two taps (`···` → `Share` → `Copy link`) to copy a story link.

Undo: Revert this commit in `mobile/Autoradio3/` and delete this changelog entry.
