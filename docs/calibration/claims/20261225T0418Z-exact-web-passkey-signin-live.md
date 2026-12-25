---
id: 20261225T0418Z-exact-web-passkey-signin-live
recorded: 2026-12-25T04:18Z
who: lead
kind: landing
p: 0.75
settle_by: 2026-12-26T04:18Z
evidence_source: deployed verification on https://choir.news/exact/ after landing and deploying exact-web-signin (Chromium and Safari/WebKit sign-in screen, plus real passkey sign-in/reload/sign-out with HttpOnly cookie and zero choir_sk_ in localStorage or IndexedDB)
status: open
---
After `lane/exact-web-signin` lands on `main` and is deployed to `https://choir.news/exact/`, opening the sign-in screen on the live origin shows the email field, passkey sign-in button, recovery link, and zero reviewer password field on bare names; a real passkey sign-in establishes an HttpOnly cookie session that survives reload, writes zero `choir_sk_` values to `localStorage` or `IndexedDB`, and signs out cleanly back to signed-out state (with cancelling an open passkey prompt returning the sign-in form without leaking a session).
