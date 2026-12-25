---
date: 2026-12-25
title: Passkey sign-in, account creation, deletion-pending cancel, and sign-out in Exact Web
class: red
---
What: added browser passkey sign-in, account creation (8-digit email code plus
passkey), deletion-pending cancel, and sign-out to shared Exact code
(`mobile/AutoradioLab/web-signin.ts`, `app-signin.ts`, `api.ts`,
`account-state.ts`, `account-delete.ts`, `account.contract`,
`account-types.contract`, `onboarding.contract`, `members-consent.contract`,
`settings.contract`, `origin.ts`, `passkey-ceremony.ts`, `words.ts`, `app.ts`)
over the web client's HttpOnly cookies — client-only, zero Go changes, zero
`choir_sk_` bearer keys asked for, kept, or logged in browsers, and
`nameLogin`/`reviewerRun` disabled in browsers. `WebSignIn.origin` carries
`apiOrigin()` for same-origin web ceremonies while keeping `app.ts` native
`ceremony.origin` pinned to literal `ORIGIN` (`https://choir.news`), preserving
`origin.test.ts` `O4`. `cancelSignIn` and `closeAuth` now supersede `signedRun`
via `send signedRun = signInCancel()` (removing sibling `mutation signedCancel`)
so Exact cancels the in-flight `@exact/passkeys` `AbortController` request and
clears `pending(signedRun)` immediately instead of sticking on "Waiting for the
passkey screen.". `probeWebSession()` coalesces concurrent in-flight
`GET /auth/session` probes via `sessionFlight` while `signInSessionRead()` stays
uncoalesced fresh. Follow-up Seat 1 fixes added: bounded 1 s retry polling
(`task webSignInClean` on `SignInView.cleaning` / `webSignInCleaning()`) so a
cancelled or superseded finish whose cookie arrives later is still logged out
even when Exact drops the old continuation (`WATCH_MS` tightened from 30 s to
16 s, `CEREMONY_TIMEOUT_MS + 1 s`); `finally { watch.answered(); }` plus
closing the watch when a cancelled finish's late session read finds no session
so a thrown/cancelled finish cannot block the next sign-in until `WATCH_MS`
(16 s; previously 30 s);
`WebRefused.unsent` keeping a deletion-cancel `offer` across pre-send refusals
(and explicitly refusing `already` signed in during `signInCancelDeletion`); and
checking `before.email` on `mode === 'signin'` so trying to sign in as a
different account while already signed in refuses instead of silently returning
`done`. Added rerunnable end-to-end proof
`scripts/proofs/exact-web-passkey-signin.mjs` (resolves `@playwright/test` from
the repo's `frontend/package.json` or git common dir, checks `EXACT2` at
startup, uses an explicit `waitForSession` poll, scans `localStorage`,
`sessionStorage`, `IndexedDB`, and `document.cookie`, asserts `HttpOnly` +
`Secure` cookies via CDP `Network.getAllCookies`, and asserts zero `/auth/app/`
or `/auth/api-keys` requests).

Why: visitors to `https://choir.news/exact/` had no way to sign in or create an
account in Exact Web, and the earlier draft lacked `inBrowser` contract wiring,
hit hardcoded `ORIGIN` on non-443 local builds, fired duplicate boot
`/auth/session` probes, left `pending(signedRun)` stuck when cancelling a
waiting WebAuthn prompt, and had the cancel-cleanup/watch/offer/email-mismatch
and proof portability gaps caught in Seat 1 review.

Proof: built and proved locally; **not proved on staging**. Seat 1 RED
re-review (DeepSeek) passed `0dfdb2035`. The prior full
166-file `bun test` ran 3,422 pass / 1 fail (3,423 tests, 538.78s), where the
sole failure was `origin.test.ts` `O4` before moving `apiOrigin()` onto
`WebSignIn.origin` and restoring `app.ts:178` to literal `ORIGIN`. After the
Option 3 and Seat 1 fixes (`W8b`, `W4b`, `W11b`, updated `W6`), all 14 affected
auth/origin/importer test files (`origin.test.ts`, `web-signin.test.ts`,
`web-session.test.ts`, `app-signin.test.ts`, `account.test.ts`,
`account-state.test.ts`, `account-delete.test.ts`, `android-auth.test.ts`,
`content-run.test.ts`, `content-speedups.test.ts`, `reviewer-signin.test.ts`,
`session-unreadable.test.ts`, `settle-once.test.ts`,
`signin-cancel-deletion.test.ts`) passed (`326 pass, 0 fail, 1385 expect()`),
`bun exact.mjs contract build app.contract --json --errors-only` printed `[]`,
and a clean from-scratch `scripts/proofs/exact-web-passkey-signin.mjs` run
without `PLAYWRIGHT_PATH` against real `cmd/auth` + stub maild + local HTTPS
`https://choir.news:<PORT>` exited 0: Chromium CDP virtual authenticator passed
all 5 checks (create account with code + passkey ceremony, 1 credential,
`HttpOnly`+`Secure` cookies, zero `choir_sk_`; reload cookie persistence; sign
out via Settings -> Account; cancel leaves no session and returns the sign-in
form; sign in again + reload + `HttpOnly`+`Secure` cookies + zero `/auth/app/` +
zero `choir_sk_`), and WebKit confirmed the sign-in form renders cleanly.
Safari's real passkey ceremony is NOT proved (Playwright WebKit has no virtual
authenticator or `--host-resolver-rules`). `signin.test.contract` and
`consent.test.contract` on the `http://127.0.0.1` web test host remain expected
off-origin / browser-disabled failures.

Replaced: unimplemented browser sign-in in Exact Web (the phone's passkey/key
flow and the Svelte desktop at `/` are unchanged).

Undo: revert the commit (browser sign-in disappears while the Svelte desktop at
`/` and native phone passkey sign-in stay intact).
