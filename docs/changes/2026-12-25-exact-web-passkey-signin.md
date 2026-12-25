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
via `send signedRun = signInCancel(hpg.platform)` (removing sibling `mutation signedCancel`)
so Exact cancels the in-flight `@exact/passkeys` `AbortController` request and
clears `pending(signedRun)` immediately instead of sticking on "Waiting for the
passkey screen.". `probeWebSession()` coalesces concurrent in-flight
`GET /auth/session` probes via `sessionFlight` while `signInSessionRead()` stays
uncoalesced fresh. Follow-up Seat 1 and Seat 2 fixes moved unwanted-session cleanup into a
dedicated `signInClean` mutation (`mutation signedClean as shape SignInEnd then
bumpClean`, `task webSignInClean when siv.cleaning and not pending(signedClean)
and not pending(siv)`) and made resource-side `probeWebSession()` always return
`TRANSIENT` whenever any watch is active (never calling `POST /auth/logout` from
a resource read that Exact can cancel on a re-ask; see
[the problem record](../problems/exact-web-cancel-cleanup-aborted-by-resource-poll-2026-12-25.md)).
Watch expiry is now split between `WATCH_SEND_MS` (30 s while `out` is true) and
`WATCH_CLEAN_MS` (16 s measured from `answeredAt` after `answered()` runs, and
never expiring mid-`endUnwanted`); `hpg.platform` is passed into sign-in actions
so `webSignInEnv('web')` fails closed (`eligible: false`) even if
`window.choirWeb` is missing; `finally { watch.answered(); }` plus closing the
watch when a cancelled finish's late session read finds no session ensures a
thrown/cancelled finish cannot block the next sign-in; `WebRefused.unsent` keeps
a deletion-cancel `offer` across pre-send refusals (and explicitly refuses
`already` signed in during `signInCancelDeletion`); and `before.email` is
checked on `mode === 'signin'` so trying to sign in as a different account while
already signed in refuses instead of silently returning `done`. Added rerunnable
end-to-end proof `scripts/proofs/exact-web-passkey-signin.mjs` (resolves
`@playwright/test` from the repo's `frontend/package.json` or git common dir,
checks `EXACT2` at startup, uses an explicit `waitForSession` poll, scans
`localStorage`, `sessionStorage`, `IndexedDB`, and `document.cookie`, asserts
`HttpOnly` + `Secure` cookies via CDP `Network.getAllCookies`, tracks `/auth/`
on `request` events to assert zero `/auth/app/` or `/auth/api-keys` calls, and
runs slow-cancel Step 5b against real `cmd/auth` with delayed `/auth/session`
and `/auth/login/finish` responses).

Why: visitors to `https://choir.news/exact/` had no way to sign in or create an
account in Exact Web, and the earlier draft lacked `inBrowser` contract wiring,
hit hardcoded `ORIGIN` on non-443 local builds, fired duplicate boot
`/auth/session` probes, left `pending(signedRun)` stuck when cancelling a
waiting WebAuthn prompt, and had the cancel-cleanup/watch/offer/email-mismatch
and proof portability gaps caught in Seat 1 review.

Proof: built and proved locally; **not proved on staging**. Prior Seat 1 RED
re-review (DeepSeek) passed `0dfdb2035`; Seat 2 RED review (Sonnet 5.6) blocked
`c4f459ce2` on the slow-cancel cleanup race recorded in
[the problem record](../problems/exact-web-cancel-cleanup-aborted-by-resource-poll-2026-12-25.md).
After the `signInClean` mutation, `WATCH_SEND_MS`/`WATCH_CLEAN_MS`, `wasOut` +
`runEndUnwanted` coalescing fix, and `platform == "web"` fail-closed guard
(`W8`, `W8b`, `W8c`, `W8d`, `W9b`, `W15`), all 17 affected
auth/origin/importer/contract test files (`web-signin.test.ts`,
`web-session.test.ts`, `app-signin.test.ts`, `account-state.test.ts`,
`account-delete.test.ts`, `account.test.ts`, `api.test.ts`,
`signin-cancel-deletion.test.ts`, `reviewer-signin.test.ts`,
`passkey-ceremony.test.ts`, `origin.test.ts`, `web-no-native.test.ts`,
`android-auth.test.ts`, `content-run.test.ts`, `content-speedups.test.ts`,
`session-unreadable.test.ts`, `settle-once.test.ts`) passed (`372 pass, 0 fail,
1606 expect()`), `bun exact.mjs contract build app.contract --json --errors-only`
printed `[]`, and a clean from-scratch `scripts/proofs/exact-web-passkey-signin.mjs`
run without `PLAYWRIGHT_PATH` against real `cmd/auth` + stub maild + local HTTPS
`https://choir.news:<PORT>` exited 0: Chromium CDP virtual authenticator passed
all 7 checks (create account with code + passkey ceremony, 1 credential,
`HttpOnly`+`Secure` cookies, zero `choir_sk_`; reload cookie persistence; sign
out via Settings -> Account; cancel leaves no session; Step `5b-1` `1.3s`
`/auth/session` + `3s` finish slow-cancel logged out; Step `5b-2` `0.6s`
`/auth/session` + `14.2s` finish slow-cancel logged out; sign in again + reload
+ `HttpOnly`+`Secure` cookies + zero `/auth/app/` + zero `choir_sk_`), and
WebKit confirmed the sign-in form renders cleanly. Safari's real passkey
ceremony is NOT proved (Playwright WebKit has no virtual authenticator or
`--host-resolver-rules`). `signin.test.contract` and `consent.test.contract` on
the `http://127.0.0.1` web test host remain expected off-origin /
browser-disabled failures. The prior full 166-file `bun test` ran before the
latest fixes (`3,422 pass / 1 fail`, where the sole failure was `O4` before
Option 3 moved `apiOrigin()` onto `WebSignIn.origin`). Both independent RED
re-review seats passed `5bac3d42c` with zero BLOCKING or REAL findings: Seat 1
(DeepSeek v4.1 Flash) and Seat 2 (Claude Sonnet 5.6; note that Sonnet
co-authored initial drafts before this fresh independent review). The
follow-up yellow/green commit updates only `scripts/proofs/exact-web-passkey-signin.mjs`
and docs (`mobile/` is unchanged from `5bac3d42c`).

Replaced: unimplemented browser sign-in in Exact Web (the phone's passkey/key
flow and the Svelte desktop at `/` are unchanged).

Undo: revert the commit (browser sign-in disappears while the Svelte desktop at
`/` and native phone passkey sign-in stay intact).
