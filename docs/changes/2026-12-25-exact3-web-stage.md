---
date: 2026-12-25
title: Autoradio Exact 3 Web staging and desktop playback
class: red
---
What: Stage separate Web inputs from AutoradioLab, with named sources, browser files and passkeys, generation-fenced desktop snapshots, shared per-account desktop-state sync (`desktop-sync.ts` over `GET`/`PUT /api/desktop/state` across Web and Mobile), and a playback director for the radio window.

Why: The old launch path always focused Radio, the frame serializer had no production caller, and desktop state lived only per browser instead of per account across Web and Mobile. Web needs a persistent trusted module, the playing document without a new window or focus change, and per-account cross-device desktop persistence that preserves Web window geometry and legacy Svelte windows when Mobile edits open pages.

Proof: Local Bun tests pass 15/15 (3 files) in `mobile/exact3-web/` and 3,639/3,639 (4 skipped, 0 failed) across 175 files in `mobile/AutoradioLab/`, including `desktop-sync.test.ts` (18/18 covering B1–B8, Seat 1 #1–#4, and topmost-z slicing), adapters, generated browser bundle, playback selection, geometry, deep-link focus precedence, account changes, and Web/Mobile per-account desktop sync (codec, geometry/mode preservation, Svelte passthrough, signed-out zero-fetch, generation-fenced sign-out/wipe, offline fallback, and same-origin Web cookie sync). On the rebuilt Exact 3 Web static bake (`exact check web` pass, `exact --static-web build` 13 files, `index.html` 15,154.9 kB raw / 745.2 kB compressed, 1,807 compiler warnings), both Playwright Chromium and Playwright WebKit restored all 16 windows cleanly (`sweep.mjs`). Earlier checkpoints: on `a65d944a3`, Chromium restored all 16 windows while WebKit hit a four-window restore race; on `d67a81049`, both Chromium and WebKit restored all 16 windows; on `17d6171ce`, both Chromium and WebKit restored all 16 windows. Signed-in staging auth and deployment remain unproved.

Replaced: No deployment, server API, or native pin changed. The staging copy substitutes browser providers for native package imports; shared desktop sync reuses the existing `/api/desktop/state` API with zero Go or Swift/Kotlin code. Note: because `desktop-sync.ts`, `pages.ts`, `desk-layout.ts`, `account.ts`, `app.ts`, and `spine.contract` live in shared `mobile/AutoradioLab/`, per-account desktop-state sync also runs on native iOS and Android (via Contract-awaited `desktopSyncPull`/`desktopSyncPush` tasks, with zero unawaited `setTimeout` timers). Transitional note: while legacy `Desktop.svelte` still runs alongside Exact during cutover, `Desktop.svelte`'s lower window cap (12) can interact with Exact's 16-window cap; Exact preserves non-Exact Svelte windows (`app_context.exact_v !== 1`) verbatim across every `GET`-before-`PUT` merge and slices the topmost 16 framed Exact windows by `z_index`.

Undo: Revert this lane. Keep the existing Web deployment and the Exact 2 Android release inputs.

Conjecture delta: The initial bake through `a65d944a3` showed that a persistent Web module can run the shared desk. First-round RED review found six adapter-boundary defects (fixed in `d67a81049`). Second-round RED review cleared all six and caught one deep-link focus regression (`wire.ts` preferring saved focus over `pg.top`), a post-await picked-file generation gap, and a sign-out save race (fixed in `17d6171ce`). Third-round RED review of `17d6171ce` cleared all prior hardening items and caught defects in the new sync layer (B1 cross-device `PUT` clobbering concurrent Svelte/Exact windows, B2 untagged signed-out cache upload on `hasExact: false`, B3 `sawSignedOut` wiping same-account cache on deferred/unreadable auth, B4 signed-in deep-link overwrite on first remote apply, B5 stale pre-`PUT` snapshot returned on subsequent `restore()`, B6 mutations during in-flight `GET`/offline lost on merge, B7 unawaited `setTimeout` incompatible with Exact 2 native, B8 blocking `GET` inside `pages.ts` `load()`, and Seat 1 #3 `putFlight` stranding writes across account switches). This checkpoint fixes all root causes via owner-tagged local caches, tri-state auth gating, local-first `load()`, deep-link re-apply, `GET`-before-`PUT` delta merge, post-`PUT` snapshot update, monotonic `putRunId`, topmost-z slicing, and Contract-awaited `desktopSyncPull`/`desktopSyncPush` tasks.

Protected surfaces: WebAuthn and same-origin session cookies, account generation changes, sign-out wipes (`desktop-sync` in `account.ts` `WIPES`), per-account `/api/desktop/state` reads/writes, local frame/page cache, file selection, downloads, and iframe isolation. The server, native app, and deployment routes are unchanged.

Evidence class: Local source inspection, generated-bundle tests, unit/integration Bun suites (`mobile/AutoradioLab` and `mobile/exact3-web`), Exact 3 static build + `exact check web`, and Playwright Chromium and WebKit 16-window sweeps (with commit and engine named per run). No signed-in staging proof yet. External acceptance is tracked separately from unit counts.

Rollback: Revert the Web lane. Keep the existing site served until acceptance.

Heresy delta: No new native logic, backend change, bearer fallback, feature switch, or permission to deploy. The staged copy adapts browser effects only; per-account desktop sync is 100% shared Exact TS.

Before staging traffic, verify all four remaining boundaries.

1. Check `web_previews` and CSP `frame-src` (currently YouTube-only) against all four iframe types: reader/bar source frames (`reader-web-frame`, `bar-web-frame`), mail originals (`mail-original-frame`), opaque PDF document frames (`doc-frame`), and YouTube embeds (including YouTube `referrerPolicy`).
2. Check browser `fetch` handling of `exactBodyTo` and `exactTimeout` with real downloads, cancellation, and timeouts.
3. Prove sign-out wipes legacy Exact 2 IndexedDB `exact-storage:<appId>` without exposing account data to a new session.
4. Prove cross-tab sign-out fencing while another tab has pending reads, downloads, and desktop writes. In-memory generations alone cover one tab.
