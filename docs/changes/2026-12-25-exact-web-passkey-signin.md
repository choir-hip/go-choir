---
date: 2026-12-25
title: Passkey sign-in, account creation, deletion-pending cancel, and sign-out in Exact Web
class: red
---
What: added browser passkey sign-in, account creation (8-digit email code plus
passkey), deletion-pending cancel, and sign-out to shared Exact code
(`mobile/AutoradioLab/web-signin.ts`, `app-signin.ts`, `api.ts`,
`account-state.ts`, `account-delete.ts`, `account.contract`,
`onboarding.contract`, `members-consent.contract`, `settings.contract`,
`origin.ts`, `passkey-ceremony.ts`, `words.ts`, `app.ts`) over the web client's
HttpOnly cookies — client-only, zero Go changes, zero `choir_sk_` bearer keys
asked for, kept, or logged in browsers, and `nameLogin`/`reviewerRun` disabled
in browsers. `WebSignIn.origin` carries `apiOrigin()` for same-origin web
ceremonies while keeping `app.ts` native `ceremony.origin` pinned to literal
`ORIGIN` (`https://choir.news`), preserving `origin.test.ts` `O4`.
`cancelSignIn` and `closeAuth` now supersede `signedRun` via
`send signedRun = signInCancel()` (removing sibling `mutation signedCancel`) so
Exact cancels the in-flight `@exact/passkeys` `AbortController` request and
clears `pending(signedRun)` immediately instead of sticking on "Waiting for the
passkey screen.". `probeWebSession()` coalesces concurrent in-flight
`GET /auth/session` probes via `sessionFlight` while `signInSessionRead()` stays
uncoalesced fresh. Added rerunnable end-to-end proof
`scripts/proofs/exact-web-passkey-signin.mjs` (using an explicit
`waitForSession` poll because Playwright `waitForFunction` with an async
predicate resolved early in the probe version).

Why: visitors to `https://choir.news/exact/` had no way to sign in or create an
account in Exact Web, and the earlier draft lacked `inBrowser` contract wiring,
hit hardcoded `ORIGIN` on non-443 local builds, fired duplicate boot
`/auth/session` probes, and left `pending(signedRun)` stuck when cancelling a
waiting WebAuthn prompt.

Proof: built and proved locally; **not proved on staging**. The prior full
166-file `bun test` ran 3,422 pass / 1 fail (3,423 tests, 538.78s), where the
sole failure was `origin.test.ts` `O4` before moving `apiOrigin()` onto
`WebSignIn.origin` and restoring `app.ts:178` to literal `ORIGIN`. After that
change, all 14 affected auth/origin/importer test files (`origin.test.ts`,
`web-signin.test.ts`, `web-session.test.ts`, `app-signin.test.ts`,
`account.test.ts`, `account-state.test.ts`, `account-delete.test.ts`,
`android-auth.test.ts`, `content-run.test.ts`, `content-speedups.test.ts`,
`reviewer-signin.test.ts`, `session-unreadable.test.ts`, `settle-once.test.ts`,
`signin-cancel-deletion.test.ts`) passed (`322 pass, 0 fail, 1353 expect()`),
`bun exact.mjs contract build app.contract --json --errors-only` printed `[]`,
and a clean from-scratch `scripts/proofs/exact-web-passkey-signin.mjs` run
against real `cmd/auth` + stub maild + local HTTPS `https://choir.news:<PORT>`
exited 0: Chromium CDP virtual authenticator passed all 5 checks (create account
with code + passkey ceremony, 1 credential, zero `choir_sk_`; reload cookie
persistence; sign out via Settings -> Account; cancel leaves no session and
returns the sign-in form; sign in again + reload + zero `choir_sk_`), and WebKit
passed the sign-in screen check up to the passkey call. Safari's real passkey
ceremony is NOT proved (Playwright WebKit has no virtual authenticator or
`--host-resolver-rules`). `signin.test.contract` and `consent.test.contract` on
the `http://127.0.0.1` web test host remain expected off-origin /
browser-disabled failures.

Replaced: unimplemented browser sign-in in Exact Web (the phone's passkey/key
flow and the Svelte desktop at `/` are unchanged).

Undo: revert the commit (browser sign-in disappears while the Svelte desktop at
`/` and native phone passkey sign-in stay intact).
