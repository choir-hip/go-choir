---
date: 2026-12-25
title: Autoradio Exact 3 Web staging and desktop playback
class: red
---
What: Stage separate Web inputs from AutoradioLab, with named sources, browser files and passkeys, generation-fenced desktop snapshots, shared per-account desktop-state sync (`desktop-sync.ts` over `GET`/`PUT /api/desktop/state` across Web and Mobile), and a playback director for the radio window.

Why: The old launch path always focused Radio, the frame serializer had no production caller, and desktop state lived only per browser instead of per account across Web and Mobile. Web needs a persistent trusted module, the playing document without a new window or focus change, and per-account cross-device desktop persistence that preserves surviving Web window geometry and legacy Svelte windows when Mobile edits open pages (note: an already-signed-in user's untagged legacy local pages/frames are deleted, not merely kept unuploaded, when the account has no Exact windows on the server).

Round 7 review of `a8d0f1228` found that a delayed frame write could outlive a wipe, early taps on a tagged cache could disappear, and unverified edits could overwrite another account’s pending changes. Frame saves and wipes now share one queue. An epoch change retires an in-flight write before the next save. No saved copy of an earlier desktop is replayed. Early page edits carry the local owner tag and replay in order only for the matching session. A conflicting session or unreadable foreign delta blocks speculative writes.

Proof: Round 7 local checks passed for all 195 targeted Lab tests, including 55 desktop sync cases, the 100-test Bun 1.4.2 order check and all 15 Web tests. The in-flight wipe test observed two deletes before the queue fix and one afterward.

Earlier local proof for `a8d0f1228` follows.
- Bun 1.4.5 `mobile/exact3-web/`: 15/15 pass (3 files, 94 expects, 1.55 s), including `wire.ts` owner-digest gating, `appliedToken:at`, `hasPendingDesktopDelta()`, `dsyncRev` max-rev parsing across `dsyncPull|dsyncPush|deskRemoteWrite`, and `deskRemoteWrite refreshes pgs`.
- Bun 1.4.5 targeted Lab suite (8 files: `desktop-sync`, `web-stage`, `desk-layout`, `account`, `content`, `session-guard`, `sign-rule`, `radio-pulse-rule`): 187 pass, 1 skip, 0 fail (3,955 expects, 4.89 s), including `desktop-sync.test.ts` (48 tests covering D1–D10, TZ, B1–B8, S1–3, R4-A1..D3, R5-1A..R5-NBs, and Round 6 repros R6-2B1, R6-1B1, R6-2B2, R6-1B2, R6-NB1, R6-NB3, and R6-NB4). Full 3,662-test local Lab suite was not re-run for this surgical checkpoint (last green local full run was on the Round 5 diff: 3,662 pass, 0 fail, 4 skipped; lane CI runs the full suite).
- Bun 1.4.2 `mobile/AutoradioLab/` order check (`account.test.ts content.test.ts web-stage.test.ts`): 100 pass, 0 fail (405 expects, 4.58 s).
- Bun 1.4.2 Exact 2 `contract build app.contract` against `EXACT2=/Users/wiz/Dev/go-choir/.lane/trees/qa-mac/mobile/.exact-src`: pass (exit 0; 1,299 slots, 5,244 derives, 123 resources, 1,408 actions, 9,690 nodes, 4,270 regions, 2,889,251 bytes).
- Exact 3 Web static bake: `exact check web` pass (exit 0, 87.8 s); `exact --static-web build . --out dist` pass (13 files, `index.html` 15,251.9 kB raw / 748.4 kB compressed, 1,813 compiler warnings).
- Playwright 16-window `sweep.mjs` on the rebuilt dist (via local `/api/` and non-`/pub/texture/` `/pub/` proxy to `https://choir.news`): Chromium `restored all 16` and WebKit `restored all 16` (exit 0).
Earlier checkpoints: `a65d944a3` (Chromium restored 16, WebKit hit 4-window restore race), `d67a81049`, `17d6171ce`, `bb5496707`, `846c59839`, and `71dec5993` (Chromium and WebKit restored 16). Signed-in staging auth, real Exact 2 native device sync, and deployment remain unproved.

Replaced: No deployment, server API, or native pin changed. The staging copy substitutes browser providers for native package imports; shared desktop sync reuses the existing `/api/desktop/state` API with zero Go or Swift/Kotlin code. Note: because `desktop-sync.ts`, `pages.ts`, `desk-layout.ts`, `account.ts`, `app.ts`, and `spine.contract` live in shared `mobile/AutoradioLab/`, per-account desktop-state sync also runs on native iOS and Android (via Contract-awaited `desktopSyncPull`/`desktopSyncPush` tasks, with zero unawaited `setTimeout` timers). Transitional note: while legacy `Desktop.svelte` still runs alongside Exact during cutover, `Desktop.svelte`'s lower window cap (12) triggers its restore-recovery UI (whose Clear action writes an empty set) when >12 windows exist; Exact preserves non-Exact Svelte windows (`app_context.exact_v !== 1`) and extra `app_context` keys on Exact windows verbatim across every `GET`-before-`PUT` merge and slices the topmost 16 framed windows by `z_index`.

Undo: Revert this lane. Keep the existing Web deployment and the Exact 2 Android release inputs.

Conjecture delta: The initial bake through `a65d944a3` showed that a persistent Web module can run the shared desk. Rounds 1–5 RED reviews drove adapter fences (`d67a81049`), deep-link focus (`17d6171ce`), first-generation sync (`bb5496707`), provenance/baseline/durable-delta invariants (`846c59839`), and the four structural simplifications (`71dec5993`). Round 6 2-seat RED review of `71dec5993` confirmed structural shifts 1, 3, and 4 fixed on both seats and blocked on 4 remaining edge cases: `preBindOps` buffering signed-out taps when no pull is running (`R6-2B1`), cold-restart `restore(vp, false)` skipping `hydratePersistedDelta` (`R6-1B1`), offline drags during `/auth/session` 503 with a tagged local cache dropped when `verifiedOwner` was empty (`R6-2B2`), and `saveDesktopCache` missing `expectedWipeEpoch` + `deskWriteSeq` / stale-write restore fencing (`R6-1B2`), plus 5 NBs (`stableJson` key sorting in signatures, preserving active push seq in `entry.txt`, `oversize` distinction in `readJsonStrict`, no `pullDesktopState` on `restore(vp, false)`, narrowed `isMissingFileError`, and `launchDeepLinkTrimmed` close ops). This checkpoint fixes those 4 blockers and 5 NBs on top of `71dec5993`, pending Round 7 independent 2-seat RED re-review and live staging proof.

Protected surfaces: WebAuthn and same-origin session cookies, account generation changes, sign-out wipes (`desktop-sync` in `account.ts` `WIPES`), per-account `/api/desktop/state` reads/writes, local frame/page cache, file selection, downloads, and iframe isolation. The server, native app, and deployment routes are unchanged.

Evidence class: Local source inspection, generated-bundle tests, unit/integration Bun suites (`mobile/AutoradioLab` and `mobile/exact3-web`), Exact 3 static build + `exact check web`, and Playwright Chromium and WebKit 16-window sweeps (with commit and engine named per run). No signed-in staging proof yet. External acceptance is tracked separately from unit counts.

Rollback: Revert the Web lane. Keep the existing site served until acceptance.

Heresy delta: No new native logic, backend change, bearer fallback, feature switch, or permission to deploy. The staged copy adapts browser effects only; per-account desktop sync is 100% shared Exact TS.

Before staging traffic, verify all four remaining boundaries.

1. Check `web_previews` and CSP `frame-src` (currently YouTube-only) against all four iframe types: reader/bar source frames (`reader-web-frame`, `bar-web-frame`), mail originals (`mail-original-frame`), opaque PDF document frames (`doc-frame`), and YouTube embeds (including YouTube `referrerPolicy`).
2. Check browser `fetch` handling of `exactBodyTo` and `exactTimeout` with real downloads, cancellation, and timeouts.
3. Prove sign-out wipes legacy Exact 2 IndexedDB `exact-storage:<appId>` without exposing account data to a new session.
4. Prove cross-tab sign-out fencing while another tab has pending reads, downloads, and desktop writes. In-memory generations alone cover one tab.
