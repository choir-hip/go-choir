---
date: 2026-12-25
title: Exact Web signed-out boot shares one session probe and fires zero 401 compute requests
class: red
---
What: added a short, strictly-invalidated cookie-session cache in
`mobile/AutoradioLab/api.ts` (`WEB_SESSION_CACHE_MS = 2000`, injectable clock
via `setWebSessionClockForTest`) holding only definitive probes (`NO_SESSION`
or authenticated), never `TRANSIENT`. `probeWebSession(true)` invalidates any
older cache/flight while coalescing concurrent fresh callers (e.g. simultaneous
401 cookie rotations) into one shared `freshSessionFlight`,
`signInSessionRead()` always reads fresh and clears it, and
opening/answering/closing a web sign-in watch, `cleanUnwantedWebSignIn`,
`logoutWebSession`, `nextGeneration`, `resetSession`, `resetSeam`,
`adoptNative` (tracking `readerUsable` for newly usable, changed usable, or
same-object unavailable->usable handles), `forgetCredentials`, origin change
(even when cache is null, via `webSessionOrigin`), and a present stored key
(`keyState`) all bump `webSessionEpoch` and drop the cache and both flights;
an in-flight read that started before an invalidation never writes the cache,
clears `discovered`, or bumps account generation. `probeWebSession(true)` drops
the cache and flights via a separate `webCacheEpoch` without bumping
`webSessionEpoch`, so concurrent 401 renewals never falsely abort unrelated
prechecks or forget the session.
Cookie-mode `send()` always probes through the 2 s cache before any authed
route: past the 2 s TTL, `/auth/session` must confirm the session before any
authed route runs. Known signed-out refuses with the same
`SignedOutError('not signed in', 'refused')` and rejected digest that a 401
produced, without firing `/api/compute/status` or the route (0 401s);
`TRANSIENT` (429/5xx/network) fails closed with `SignedOutError(..., 'unknown')`
without wiping or sending the route (preventing stale `X-Choir-Computer` bleed
during `/auth/session` outages); a stale probe whose `webSessionEpoch` moved (on
either precheck or 401 renewal) or a pre-renewal `NO_SESSION` whose
`webCacheEpoch` moved throws `unknown` without refusing or sending; an account
switch found during precheck throws `SignedOutError('signed out while the
request was in flight')` before sending the old account's request; and the 401
cookie-rotation retry calls `probeWebSession(true)` so simultaneous 401s share
one fresh cookie rotation.
No Go changes, zero `choir_sk_` keys, zero `/auth/app/*` requests.
Why: a live WebKit trace of `https://choir.news/exact/` at `309822791`,
`2026-12-25T07:44:41Z`, showed every signed-out visit firing 7×
`GET /auth/session` (all `200 {"authenticated":false}`) plus 3× `401 GET
/api/compute/status` in 4.5 s: `sessionFlight` cleared immediately after
resolve, so every boot account read asked again, and cookie-mode
`send()`/`computerId()` fired compute discovery before checking known
signed-out state. Once `exact-landing-embed` ships in `paper-train-3`, every
landing-page visitor would pay the same storm. Record:
[the problem record](../problems/exact-web-signed-out-boot-fires-ten-auth-requests-2026-12-25.md).
Proof: all 20 auth Bun test files (`account-delete`, `account-state`,
`account`, `android-auth`, `api`, `app-signin`, `onboarding-survey`,
`onboarding`, `origin`, `passkey-ceremony`, `reviewer-signin`,
`session-guard`, `session-reasons`, `session-unreadable`, `settings`,
`signin-cancel-deletion`, `take-session`, `texture-v2`, `web-session`,
`web-signin`) passed with `581 pass, 0 fail, 3163 expect()` (including
regression tests for Seat 1 BLOCK/BLEED_TRANSIENT/REAL/B1/B2/R1–R3/N1–N3,
ORIGIN-RACE, ADOPT-REAVAILABLE, and Seat 2 REAL-1/REAL-2/R1–R6/NIT-1/NIT-2/N1);
`bun exact.mjs contract build app.contract --json --errors-only` printed `[]`;
from-scratch `node scripts/proofs/exact-web-passkey-signin.mjs` (strict
signed-out boot check: `GET /auth/session === 1`, `/api/compute/status === 0`,
`401 /api/compute/status === 0` in first 4.5 s) exited 0: before on the unfixed
tree Chromium boot counted `GET /auth/session=7, 401 /api/compute/status=2`
(live WebKit trace 7/3), after fix Chromium boot counted `1 / 0 (401=0)` and
WebKit boot counted `1 / 0 (401=0)`, with all existing Chromium passkey
create/reload/sign-out/cancel/slow-cancel/re-login checks and the WebKit
sign-in-screen check passing. Not proved on staging; awaiting 2-seat RED
re-review and landing.
Replaced: `probeWebSession()`'s immediate post-resolve `sessionFlight` reset
(no cache) and cookie-mode `send()` firing `/api/compute/status` before checking
a known signed-out session.
Undo: revert the commit (`api.ts` and tests/proof/docs return to immediate
live probes and pre-probe compute discovery).
