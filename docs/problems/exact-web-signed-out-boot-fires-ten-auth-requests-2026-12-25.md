# Exact Web signed-out boot fires ten unnecessary auth requests (2026-12-25)

Standing: governing | kind: happened | settled-by: clean local `scripts/proofs/exact-web-passkey-signin.mjs` signed-out boot count check (`GET /auth/session === 1`, `/api/compute/status === 0`, `401 /api/compute/status === 0` during the first 4.5 s) passing on Chromium and WebKit, and all 20 auth Bun test files passing

## Problem

Every signed-out visit to `https://choir.news/exact/` fired ten unnecessary
authentication round trips in the first 4.5 s: seven `GET /auth/session` requests
(all `200 {"authenticated":false}`) and three `401 GET /api/compute/status`
requests. Once `exact-landing-embed` ships in `paper-train-3`, every signed-out
visitor to the landing page will pay this storm again.

## Evidence

Live WebKit trace of `https://choir.news/exact/` at commit
`3098227917bfbd0f8a4469ab93abb1ef9fd5289f`, `2026-12-25T07:44:41Z`:

| Request | Count | Answer |
| --- | --- | --- |
| `GET /auth/session` | 7 | `200 {"authenticated":false}` |
| `GET /api/compute/status` | 3 | `401` |

Total: 10 auth round trips in 4.5 s on a signed-out boot.

## Belief

Two defects in `mobile/AutoradioLab/api.ts` combine:

1. **No short-lived cache around the cookie probe.** `probeWebSession()` coalesced
   only concurrent in-flight `GET /auth/session` calls via `sessionFlight`, then
   cleared `sessionFlight` the moment the promise settled. Every later account
   card, auth state, settle, and route-discovery read within the same boot asked
   `/auth/session` again (seven times).
2. **Cookie-mode `send()` / `computerId()` asks `/api/compute/status` without
   checking known signed-out state.** On the web with no kept key, `send()`
   proceeds in cookie mode, and `computerId('', '')` immediately fires
   `/api/compute/status` before the caller has established a session. Each of the
   three boot routes that reaches `send()` therefore fires one `401
   /api/compute/status`, then triggers a retry-path `GET /auth/session`, which
   answers signed out and turns the reply into `SignedOutError` (`refused`).

## Fix

- Add a short, strictly-invalidated cache in `api.ts` (`WEB_SESSION_CACHE_MS =
  2000`) that holds only definitive answers (`NO_SESSION` or authenticated),
  never `TRANSIENT`. `probeWebSession(true)` drops cache/flights via
  `webCacheEpoch` (without bumping `webSessionEpoch`) and refreshes the cache,
  and `signInSessionRead()` always reads fresh and clears it. Sign-in watch
  open/cleanup, logout, generation bumps, session/seam resets, usable
  native-handle adoption (including same-object unavailable->usable), a stored
  key, origin change (even when cache is null via `webSessionOrigin`), and
  forgotten credentials all bump `webSessionEpoch` and drop the cache and both
  flights. An in-flight read that started before an invalidation never writes
  the cache or clears `discovered`.
- In cookie-mode `send()`, probe the session (using the short 2 s cache) before
  any authed request. Past the 2 s TTL, `/auth/session` must confirm the session
  before any authed route runs. Known signed out refuses immediately with the
  existing `SignedOutError` refusal semantics and fires **0**
  `/api/compute/status` requests; `TRANSIENT` (429/5xx/network) fails closed
  with `SignedOutError(..., 'unknown')` without wiping or sending the route
  (preventing stale `X-Choir-Computer` bleed during `/auth/session` outages); a
  stale probe whose `webSessionEpoch` moved (or a pre-renewal `NO_SESSION` whose
  `webCacheEpoch` moved) throws `unknown` without refusing or sending; an
  account switch found during precheck throws before sending the old account's
  request. The 401 cookie-rotation retry shares one `freshSessionFlight` via
  `probeWebSession(true)` and enforces the `webSessionEpoch` guard without
  aborting unrelated concurrent prechecks.

## Remaining error

- The live trace was captured on WebKit; the rerunnable proof checks Chromium and
  WebKit initial boot locally, and staging verification awaits landing.
- Within the 2 s cache window, cross-tab sign-in, expiry, or account switch can
  take up to 2 s to be noticed on resource reads and authed requests; past 2 s,
  `/auth/session` must confirm before any authed route runs (and fails closed
  on `TRANSIENT` without sending). The sign-in screen's own reads
  (`signInSessionRead`) and all auth mutations stay fresh immediately.
