---
date: 2026-12-25
title: Autoradio Exact 3 Web staging and desktop playback
class: red
---
What: Stage separate Web inputs from AutoradioLab, with named sources, browser files and passkeys, generation-fenced desktop snapshots, shared per-account desktop-state sync (`desktop-sync.ts` over `GET`/`PUT /api/desktop/state` across Web and Mobile), and a playback director for the radio window.

Why: The old launch path always focused Radio, the frame serializer had no production caller, and desktop state lived only per browser instead of per account across Web and Mobile. Web needs a persistent trusted module, the playing document without a new window or focus change, and per-account cross-device desktop persistence that preserves surviving Web window geometry and legacy Svelte windows when Mobile edits open pages (note: an already-signed-in user's untagged legacy local pages/frames are deleted, not merely kept unuploaded, when the account has no Exact windows on the server).

Proof: Verified locally with:
- Bun 1.4.5 `mobile/exact3-web/`: 15/15 pass (3 files, 93 expects, 1.56 s), including `wire.ts` owner-digest gating, `appliedToken:at`, `dsyncRev` max-rev parsing across `dsyncPull|dsyncPush|deskRemoteWrite`, and `deskRemoteWrite refreshes pgs`.
- Bun 1.4.5 `mobile/AutoradioLab/` full suite: 3,662 pass, 0 fail, 4 skipped across 175 files (183,101 expects, 499.55 s), including `desktop-sync.test.ts` (41 tests covering D1–D10, TZ, B1–B8, S1–3, R4-A1..D3, and Round 5 structural-shift repros R5-1A, R5-1B, R5-1C, R5-1K, R5-2B1, R5-2B2 [X2+X4], R5-2B3, R5-2B4, R5-2N1, R5-2N2, R5-2N3, and R5-NBs [NB #1, #4, #5]) and order-isolated `web-stage.test.ts`.
- Bun 1.4.5 targeted Lab suite (8 files: `desktop-sync`, `web-stage`, `desk-layout`, `account`, `content`, `session-guard`, `sign-rule`, `radio-pulse-rule`): 180 pass, 1 skip, 0 fail (3,924 expects, 4.77 s).
- Bun 1.4.2 `mobile/AutoradioLab/` order check (`account.test.ts content.test.ts web-stage.test.ts`): 100 pass, 0 fail (405 expects, 4.55 s).
- Bun 1.4.2 Exact 2 `contract build app.contract` against `EXACT2=/Users/wiz/Dev/go-choir/.lane/trees/qa-mac/mobile/.exact-src`: pass (exit 0; 1,290 slots, 5,207 derives, 123 resources, 1,399 actions, 9,630 nodes, 4,234 regions, 2,869,674 bytes).
- Exact 3 Web static bake: `exact check web` pass (exit 0, 90.1 s); `exact --static-web build . --out dist` pass (13 files, `index.html` 15,155.2 kB raw / 746.3 kB compressed, 1,806 compiler warnings).
- Playwright 16-window `sweep.mjs` on the rebuilt dist (via local `/api/` and non-`/pub/texture/` `/pub/` proxy to `https://choir.news`): Chromium `restored all 16` and WebKit `restored all 16` (exit 0).
Earlier checkpoints: `a65d944a3` (Chromium restored 16, WebKit hit 4-window restore race), `d67a81049`, `17d6171ce`, `bb5496707`, and `846c59839` (Chromium and WebKit restored 16). Signed-in staging auth, real Exact 2 native device sync, and deployment remain unproved.

Replaced: No deployment, server API, or native pin changed. The staging copy substitutes browser providers for native package imports; shared desktop sync reuses the existing `/api/desktop/state` API with zero Go or Swift/Kotlin code. Note: because `desktop-sync.ts`, `pages.ts`, `desk-layout.ts`, `account.ts`, `app.ts`, and `spine.contract` live in shared `mobile/AutoradioLab/`, per-account desktop-state sync also runs on native iOS and Android (via Contract-awaited `desktopSyncPull`/`desktopSyncPush` tasks, with zero unawaited `setTimeout` timers). Transitional note: while legacy `Desktop.svelte` still runs alongside Exact during cutover, `Desktop.svelte`'s lower window cap (12) triggers its restore-recovery UI (whose Clear action writes an empty set) when >12 windows exist; Exact preserves non-Exact Svelte windows (`app_context.exact_v !== 1`) and extra `app_context` keys on Exact windows verbatim across every `GET`-before-`PUT` merge and slices the topmost 16 framed windows by `z_index`.

Undo: Revert this lane. Keep the existing Web deployment and the Exact 2 Android release inputs.

Conjecture delta: The initial bake through `a65d944a3` showed that a persistent Web module can run the shared desk. Rounds 1–3 RED reviews caught adapter-boundary defects (`d67a81049`), deep-link focus precedence and sign-out races (`17d6171ce`), and first-generation sync defects (`bb5496707`). Round 4 2-seat RED review of `bb5496707` drove the Round 4 provenance/baseline/durable-delta changes in `846c59839`. Round 5 2-seat RED review of `846c59839` confirmed 30-page cap trim, deep-link hygiene, `wire.ts` digest check, `web-cookie` `rejectedDigest`, `owner_id` check, test isolation, topmost-16 slicing, empty frame overwrite, extra `app_context` preservation, and dead `wipeLocal` removal, and blocked on: `restore()`-derived `stageBaseline` diverging from the UI stage across resizes and absorbed remote moves, deferred `commit()` stamping untagged frames after `wipeDeskFrames`, refused reads masquerading as missing files in `hydratePersistedDelta` and `loadDesktop`, `enqueueDeltaWrite` overwriting unhydrated `DESK_SYNC_DELTA_FILE`, `desktopSyncDeltaSeq` resetting to `0` after `PUT`, Web cookie offline cold-start drags with `allowWebProbe=false`, early pre-bind taps lost during initial auth+GET, and smaller edge cases (`owner_id` empty fail-closed, `preOwner` deep-link ops, `mergeDeltaOntoRemote` 30-page cap, concurrent mid-PUT delta drain, and missing `Ring-Expedite:` trailers on two intermediate commits). This checkpoint applies four structural simplifications (commit-to-commit UI baseline per applied generation with `absorbedRemote` `syncEpoch` bump, synchronous provenance + `deskWipeEpoch` fence + pre-GET local tagged confirmation + `preBindOps`, single strict `readJsonStrict` + hydrate-before-write in `deltaSaveChain`, and monotonic module-level `nextDeltaSeq` + `inFlightDelta` drain + remaining edge-case fixes), pending Round 6 independent 2-seat RED re-review and live staging proof.

Protected surfaces: WebAuthn and same-origin session cookies, account generation changes, sign-out wipes (`desktop-sync` in `account.ts` `WIPES`), per-account `/api/desktop/state` reads/writes, local frame/page cache, file selection, downloads, and iframe isolation. The server, native app, and deployment routes are unchanged.

Evidence class: Local source inspection, generated-bundle tests, unit/integration Bun suites (`mobile/AutoradioLab` and `mobile/exact3-web`), Exact 3 static build + `exact check web`, and Playwright Chromium and WebKit 16-window sweeps (with commit and engine named per run). No signed-in staging proof yet. External acceptance is tracked separately from unit counts.

Rollback: Revert the Web lane. Keep the existing site served until acceptance.

Heresy delta: No new native logic, backend change, bearer fallback, feature switch, or permission to deploy. The staged copy adapts browser effects only; per-account desktop sync is 100% shared Exact TS.

Before staging traffic, verify all four remaining boundaries.

1. Check `web_previews` and CSP `frame-src` (currently YouTube-only) against all four iframe types: reader/bar source frames (`reader-web-frame`, `bar-web-frame`), mail originals (`mail-original-frame`), opaque PDF document frames (`doc-frame`), and YouTube embeds (including YouTube `referrerPolicy`).
2. Check browser `fetch` handling of `exactBodyTo` and `exactTimeout` with real downloads, cancellation, and timeouts.
3. Prove sign-out wipes legacy Exact 2 IndexedDB `exact-storage:<appId>` without exposing account data to a new session.
4. Prove cross-tab sign-out fencing while another tab has pending reads, downloads, and desktop writes. In-memory generations alone cover one tab.
