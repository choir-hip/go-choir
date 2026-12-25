# Exact Web cancel cleanup aborted by resource polling (2026-12-25)

Standing: governing | kind: happened | settled-by: live Chromium drill against real `cmd/auth` with delayed `/auth/session` and `/auth/login/finish` responses in `scripts/proofs/exact-web-passkey-signin.mjs` (Step 5b) passing after the fix, plus `web-signin.test.ts` `W8`, `W8b`, `W8c`, `W8d`, and `W9b` | note: Safari's real WebAuthn ceremony remains unproven locally

## Problem

When a visitor on Exact Web pressed Cancel while a passkey sign-in finish request was in flight over a slow connection, the browser could remain signed in after Cancel with `POST /auth/logout` never sent.

## Evidence

Seat 2 RED review of `lane/exact-web-signin` at `c4f459ce2` ran Chromium against real `cmd/auth` with proxy delays on `/auth/session` and `/auth/login/finish`, pressing Cancel while `/auth/login/finish` was in flight:

| `/auth/session` delay | Finish delay | Result |
| --- | --- | --- |
| none, 0.4 s, or 0.7 s | 3 s | session ended correctly |
| 1.3 s, run 1 | 3 s | **still signed in**; `POST /auth/logout` never sent |
| 1.3 s, run 2 | 3 s | logged out at 19.0 s, about 1 s before the watch expired |
| 0.6 s | 14.6 s | **still signed in**; `POST /auth/logout` never sent |

## Belief

Three defects combined:

1. **Cleanup ran inside a resource read polled every 1 s.** `task webSignInClean` bumped `lockTick` every second, re-asking `accountState` -> `probeWebSession()` -> `endUnwanted()`. When `GET /auth/session` took longer than 1 s, Exact's "answer let go" rule dropped the prior resource answer before it could proceed to `POST /auth/logout`.
2. **Watch expiry ran from send time, not reply time.** `WATCH_MS` (16 s) began in `openWebSignIn()` before the finish request answered (up to 15 s), leaving too little time for `GET /auth/session` + `POST /auth/logout` after a slow finish reply, and `if (watch !== w)` skipped logout once the watch expired.
3. **Defence-in-depth browser fallback.** `webSignInEnv()` returned `undefined` whenever `inBrowser()` was false (for instance if `window.choirWeb` failed to initialize), letting sign-in fall back to `/auth/app/*` bearer-key routes even when the contract reported `platform == "web"`.

## Fix

- Move unwanted-session cleanup (`GET /auth/session` + `POST /auth/logout`) into a dedicated mutation (`signedClean = signInClean()`, `cleanUnwantedWebSignIn()`) guarded by `when siv.cleaning and not pending(signedClean) and not pending(siv)` so Exact never cancels an in-flight cleanup on a timer tick.
- Make resource-side `probeWebSession()` always return `TRANSIENT` whenever any watch is active (wanted or unwanted) and never call `POST /auth/logout`.
- Split `WATCH_MS` into `WATCH_SEND_MS = 30000` (send-based upper bound only while `out === true`) and `WATCH_CLEAN_MS = 16000` (measured from `answeredAt` after `answered()` runs), and keep the watch alive while `cleaningWatch === watch` is actively executing `endUnwanted`.
- Capture `wasOut = w.out` before `readWebSession()` inside `endUnwanted` and never coalesce a post-reply `runEndUnwanted` onto a pre-reply `cleanFlight`, so a `GET /auth/session` sent before `answered()` cannot clear `watch` or return a stale `NO_SESSION` when its reply arrives after `answered()`.
- Pass `hpg.platform` into the sign-in actions/handlers so `webSignInEnv('web')` fails closed (`eligible: false`) even if `window.choirWeb` is absent.

## Remaining error

- Playwright WebKit has no virtual authenticator or `--host-resolver-rules`, so Safari's real WebAuthn ceremony is still not proved locally.
- The local proof covers Chromium with proxy-injected delays against real `cmd/auth`; staging verification awaits landing.
- The cancel watch is memory-only: reloading or closing the tab after Cancel, or a logout that keeps failing for the full 16 s cleanup window, can still leave the browser signed in.
