---
date: 2026-12-25
title: Autoradio Exact 3 Web staging and desktop playback
class: red
---
What: Stage separate Web inputs from AutoradioLab, with named sources, browser files and passkeys, generation-fenced desktop snapshots, shared per-account desktop-state sync (`desktop-sync.ts` over `GET`/`PUT /api/desktop/state` across Web and Mobile), and a playback director for the radio window.

Why: The old launch path always focused Radio, the frame serializer had no production caller, and desktop state lived only per browser instead of per account across Web and Mobile. Web needs a persistent trusted module, the playing document without a new window or focus change, and per-account cross-device desktop persistence that preserves surviving Web window geometry and legacy Svelte windows when Mobile edits open pages (note: an already-signed-in user's untagged legacy local pages/frames are deleted, not merely kept unuploaded, when the account has no Exact windows on the server).

Proof: Verified locally with:
- Bun 1.4.5 `mobile/exact3-web/`: 15/15 pass (3 files, 87 expects), including `wire.ts` owner-digest gating and `deskWriteSeq` push triggering.
- Bun 1.4.5 `mobile/AutoradioLab/` full suite: 3,650 pass, 0 fail, 4 skipped across 175 files (183,053 expects), including `desktop-sync.test.ts` (29 tests covering D1–D10, TZ, B1–B8, S1–3, and Round 4 invariants R4-A1..D3 including offline cold-start drag `R4-C2`) and order-isolated `web-stage.test.ts`.
- Bun 1.4.2 `mobile/AutoradioLab/` order check (`account.test.ts content.test.ts web-stage.test.ts`): 100 pass, 0 fail.
- Bun 1.4.2 Exact 2 `contract build app.contract` against `EXACT2=/Users/wiz/Dev/go-choir/.lane/trees/qa-mac/mobile/.exact-src`: pass (exit 0; 1,290 slots, 5,207 derives, 123 resources, 1,399 actions, 9,630 nodes, 4,234 regions, 2,869,674 bytes).
- Exact 3 Web static bake: `exact check web` pass (exit 0, 128.0 s); `exact --static-web build . --out dist` pass (13 files, `index.html` 15,155.0 kB raw / 746.0 kB compressed, 1,806 compiler warnings).
- Playwright 16-window `sweep.mjs` on the rebuilt dist: Chromium `restored all 16` and WebKit `restored all 16` (exit 0).
Earlier checkpoints: `a65d944a3` (Chromium restored 16, WebKit hit 4-window restore race), `d67a81049`, `17d6171ce`, and `bb5496707` (Chromium and WebKit restored 16). Signed-in staging auth, real Exact 2 native device sync, and deployment remain unproved.

Replaced: No deployment, server API, or native pin changed. The staging copy substitutes browser providers for native package imports; shared desktop sync reuses the existing `/api/desktop/state` API with zero Go or Swift/Kotlin code. Note: because `desktop-sync.ts`, `pages.ts`, `desk-layout.ts`, `account.ts`, `app.ts`, and `spine.contract` live in shared `mobile/AutoradioLab/`, per-account desktop-state sync also runs on native iOS and Android (via Contract-awaited `desktopSyncPull`/`desktopSyncPush` tasks, with zero unawaited `setTimeout` timers). Transitional note: while legacy `Desktop.svelte` still runs alongside Exact during cutover, `Desktop.svelte`'s lower window cap (12) triggers its restore-recovery UI (whose Clear action writes an empty set) when >12 windows exist; Exact preserves non-Exact Svelte windows (`app_context.exact_v !== 1`) and extra `app_context` keys on Exact windows verbatim across every `GET`-before-`PUT` merge and slices the topmost 16 framed windows by `z_index`.

Undo: Revert this lane. Keep the existing Web deployment and the Exact 2 Android release inputs.

Conjecture delta: The initial bake through `a65d944a3` showed that a persistent Web module can run the shared desk. Rounds 1–3 RED reviews caught adapter-boundary defects (`d67a81049`), deep-link focus precedence and sign-out races (`17d6171ce`), and first-generation sync defects (`bb5496707`). Round 4 2-seat RED review of `bb5496707` confirmed tri-state boot auth, Contract-awaited sync, local-first `pages.ts` `load()`, topmost `slice(-MAX_WINDOWS)` in `parseServerDesktopState`, and integer/mode sanitization, and blocked on: untagged signed-out pages/frames being stamped during in-flight initial `GET` (Seat 1 #2 / Seat 2 B1), passive restores and small-viewport clamping overwriting remote window geometry/mode (Seat 1 #1 / Seat 2 B2–B3), volatile `pendingDelta` lost across restarts / suppressed after 503 / missing from `restore()` overlay (Seat 2 B4), 30-page cap trims omitting remote close ops (Seat 2 B5), delayed `launchDeepLink` resurrection after failed boot `GET` (Seat 1 #3 / Seat 2 N2), `web-stage.test.ts` test-order pollution (Seat 2 N1), and related edge cases (`owner_id` cross-tab check, extra `app_context` keys, `validatedFrames`/`saveDesktopCache` bottommost-16 slicing, empty framed list disk cache overwrite, `web-cookie` `rejectedDigest`, `markAccountTransition` unconditional reset, `answers-let-go` flight recovery, and dead `wipeLocal`). This checkpoint addresses those findings via four structural invariants (separate `verifiedOwnerDigest` with `confirmVerifiedLocalOwner` for same-account offline cold starts, per-window `stageBaseline` diff, durable owner-tagged `DESK_SYNC_DELTA_FILE` + reconnect push + restore overlay, and cap-trim/deep-link/isolation/flight hygiene), pending Round 5 independent 2-seat RED re-review and live staging proof.

Protected surfaces: WebAuthn and same-origin session cookies, account generation changes, sign-out wipes (`desktop-sync` in `account.ts` `WIPES`), per-account `/api/desktop/state` reads/writes, local frame/page cache, file selection, downloads, and iframe isolation. The server, native app, and deployment routes are unchanged.

Evidence class: Local source inspection, generated-bundle tests, unit/integration Bun suites (`mobile/AutoradioLab` and `mobile/exact3-web`), Exact 3 static build + `exact check web`, and Playwright Chromium and WebKit 16-window sweeps (with commit and engine named per run). No signed-in staging proof yet. External acceptance is tracked separately from unit counts.

Rollback: Revert the Web lane. Keep the existing site served until acceptance.

Heresy delta: No new native logic, backend change, bearer fallback, feature switch, or permission to deploy. The staged copy adapts browser effects only; per-account desktop sync is 100% shared Exact TS.

Before staging traffic, verify all four remaining boundaries.

1. Check `web_previews` and CSP `frame-src` (currently YouTube-only) against all four iframe types: reader/bar source frames (`reader-web-frame`, `bar-web-frame`), mail originals (`mail-original-frame`), opaque PDF document frames (`doc-frame`), and YouTube embeds (including YouTube `referrerPolicy`).
2. Check browser `fetch` handling of `exactBodyTo` and `exactTimeout` with real downloads, cancellation, and timeouts.
3. Prove sign-out wipes legacy Exact 2 IndexedDB `exact-storage:<appId>` without exposing account data to a new session.
4. Prove cross-tab sign-out fencing while another tab has pending reads, downloads, and desktop writes. In-memory generations alone cover one tab.
