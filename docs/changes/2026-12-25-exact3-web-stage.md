---
date: 2026-12-25
title: Autoradio Exact 3 Web staging and desktop playback
class: red
---
What: Stage separate Web inputs from AutoradioLab, with named sources, browser files and passkeys, generation-fenced desktop snapshots, shared per-account desktop-state sync (`desktop-sync.ts` over `GET`/`PUT /api/desktop/state` across Web and Mobile), and a playback director for the radio window.

Why: The old launch path always focused Radio, the frame serializer had no production caller, and desktop state lived only per browser instead of per account across Web and Mobile. Web needs a persistent trusted module, the playing document without a new window or focus change, and per-account cross-device desktop persistence that preserves Web window geometry and legacy Svelte windows when Mobile edits open pages.

Proof: Local Bun tests pass 15/15 in `mobile/exact3-web/` and 3,589/3,589 (4 skipped, 0 failed) in `mobile/AutoradioLab/`, covering the adapters, generated browser bundle, playback selection, geometry, deep-link focus precedence, account changes, and Web/Mobile per-account desktop sync (codec, geometry/mode preservation, Svelte passthrough, signed-out zero-fetch, generation-fenced sign-out/wipe, offline fallback, and same-origin Web cookie sync). On the rebuilt Exact 3 Web static bake (`exact check web` pass, `exact --static-web build` 13 files, `index.html` 743.5 kB compressed), both Playwright Chromium and Playwright WebKit restored all 16 windows cleanly (`sweep.mjs`). Earlier checkpoints: on `a65d944a3`, Chromium restored all 16 windows while WebKit hit a four-window restore race; on `d67a81049`, both Chromium and WebKit restored all 16 windows. Signed-in staging auth and deployment remain unproved.

Replaced: No deployment, server API, or native pin changed. The staging copy substitutes browser providers for native package imports; shared desktop sync reuses the existing `/api/desktop/state` API with zero Go or Swift/Kotlin code.

Undo: Revert this lane. Keep the existing Web deployment and the Exact 2 Android release inputs.

Conjecture delta: The initial bake through `a65d944a3` showed that a persistent Web module can run the shared desk. First-round RED review found six adapter-boundary defects (missing-file `NotFoundError` mapping, picked-file `stat`/`rm`, same-origin untrusted frames, stale restore generation, retained desktop gesture state, and late download fencing), fixed in `d67a81049`. Second-round RED review cleared all six and caught one deep-link focus regression (`wire.ts` preferring saved focus over `pg.top`), a post-await picked-file generation gap, and a sign-out save race. This checkpoint fixes those and lifts desktop state from browser-local storage to per-account server sync (`GET`/`PUT /api/desktop/state`) shared by Web and Mobile while keeping local files as offline/signed-out cache, preserving surviving Web geometry/mode across Mobile mutations, and passing legacy Svelte windows through untouched.

Protected surfaces: WebAuthn and same-origin session cookies, account generation changes, sign-out wipes (`desktop-sync` in `account.ts` `WIPES`), per-account `/api/desktop/state` reads/writes, local frame/page cache, file selection, downloads, and iframe isolation. The server, native app, and deployment routes are unchanged.

Evidence class: Local source inspection, generated-bundle tests, unit/integration Bun suites (`mobile/AutoradioLab` and `mobile/exact3-web`), Exact 3 static build + `exact check web`, and Playwright Chromium and WebKit 16-window sweeps (with commit and engine named per run). No signed-in staging proof yet. External acceptance is tracked separately from unit counts.

Rollback: Revert the Web lane. Keep the existing site served until acceptance.

Heresy delta: No new native logic, backend change, bearer fallback, feature switch, or permission to deploy. The staged copy adapts browser effects only; per-account desktop sync is 100% shared Exact TS.

Before staging traffic, verify all four remaining boundaries.

1. Check `web_previews` and CSP `frame-src` (currently YouTube-only) against all four iframe types: reader/bar source frames (`reader-web-frame`, `bar-web-frame`), mail originals (`mail-original-frame`), opaque PDF document frames (`doc-frame`), and YouTube embeds (including YouTube `referrerPolicy`).
2. Check browser `fetch` handling of `exactBodyTo` and `exactTimeout` with real downloads, cancellation, and timeouts.
3. Prove sign-out wipes legacy Exact 2 IndexedDB `exact-storage:<appId>` without exposing account data to a new session.
4. Prove cross-tab sign-out fencing while another tab has pending reads, downloads, and desktop writes. In-memory generations alone cover one tab.
