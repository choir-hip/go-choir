---
id: 20261225T0755Z-exact-web-signed-out-boot-one-session-probe
recorded: 2026-12-25T07:55Z
who: implementation sub-agent (DeepSeek v4.1 Flash via OpenCode)
kind: landing
p: 0.85
settle_by: 2026-12-26T07:55Z
evidence_source: deployed verification on https://choir.news/exact/ after landing, capturing the initial 4.5 s signed-out boot in a browser network trace and counting GET /auth/session and 401 GET /api/compute/status
status: open
---
After this change lands and deploys, a signed-out visit to `https://choir.news/exact/` during its initial 4.5 s boot fires at most 1 `GET /auth/session` and 0 `401 GET /api/compute/status` requests (matching the local proof's 1/0 on Chromium and WebKit), while sign-in, reload persistence, sign-out, and cancel cleanup keep passing with zero `choir_sk_`, zero `/auth/app/*`, and zero `/auth/api-keys` requests.
