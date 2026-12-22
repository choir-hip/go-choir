---
date: 2026-12-22
title: Exact Web signs in with the browser's cookie session, and Caddy compresses its payloads
class: orange
---
What: A page on the API's own origin that holds no key now uses the web client's HttpOnly cookie session (`mobile/AutoradioLab/api.ts`, `origin.ts`): signed-in requests carry `credentials: 'include'` and no Authorization, a 401 renews once through `GET /auth/session`, the account state follows that probe, and sign-out is `POST /auth/logout` followed by every shared wipe. Another account's cookie, or an ended session, wipes the stored data of the last one; a probe that could not be answered wipes nothing. Caddy's `encode` list (`nix/choir-home.nix`, both the text and `edgeUpstreams.compression`) adds `application/wasm`, `application/vnd.exact.plan` and `text/wgsl`.

Why: Exact Web has no Keychain key, so every signed-in route on `/exact/` (Choir Desk Live, Files, Mail, Textures, Notebook, Computers) answered "not signed in"; and the Exact Web binaries went out uncompressed.

Proof: not proved in a browser or on staging. `bun test` in `mobile/AutoradioLab` (failure list in `web-session.test.ts`), the app contract build, and `scripts/test-home-role-eval.py`. Missing: a signed-in browser run on a deployed `/exact/`, and the `Content-Encoding` of a served `.wasm` and `.plan`.

Replaced: the web host's permanent signed-out state for anyone without a kept key. A phone's Keychain key and a key already kept in a browser are used as before.

Undo: revert the commit. Nothing is stored that an older build reads differently; a browser's account stamp is a digest of the user id.
