---
date: 2026-12-30
title: Add Exact 3 native passkey & reviewer sign-in, in-app deletion, Android privacy policy, and Play AAB export
class: orange
---

What: Added native iOS and Android account authentication to the shared Exact 3 client (`mobile/Autoradio3/account-host.ts`, `secrets-host.ts`, `secrets-native.ts`, `app.contract`, `app.ts`, `ask.ts`, `app.json`, `stage-app.sh`) backed by `@exact/passkeys` (`passkeys.rpId = "choir.news"`, iOS `associatedDomains: ["webcredentials:choir.news"]`) and `exact:secrets` (`secret.keep choir.key` and `secret.keep choir.key-id` in Apple Keychain / Android Keystore-wrapped files). Native sessions resolve the authoritative internal `owner_id` (via `/auth/whoami` + `/api/compute/status` + `/api/desktop/state`) and attach `X-Choir-Computer` automatically on signed-in requests outside `/auth/*` and `/api/compute/status`, including rewritten `/api/platform/{takes,youtube}/scoped` routes (preserving query strings) so UGC report/block/delete, Takes, and desk sync work natively alongside signed-out listening. Added Exact-2-style no-`@` reviewer sign-in (`POST /auth/app/demo/login`), native in-app passkey-confirmed account deletion (`POST /auth/account/delete/{begin,finish}` with explicit reviewer refusal), explicit two-step registration code verification (`Verify code` -> `Create account with passkey`), and fail-closed logout revocation and locked-keystore handling. Added `mobile/Autoradio3/build-play-aab.sh` for signed Play Store `.aab` export (`news.choir.autoradio`, `1.3.0`, build `1`, 16 KiB aligned, embedded native debug symbols + R8 mapping, receipt verified, credentials loaded inside subshell without argv exposure) and updated `frontend/public/legal/privacy-policy.md` to cover both iPhone and Android accurately. Note: Android production passkey domain trust (`internal/appids/appids.go` `AndroidPasskeyApps` + `nix/choir-home.nix` `AUTH_RP_ORIGINS`) awaits Google Play App Signing's app-signing certificate SHA-256 minted on first `.aab` upload.

Why: Google Play Store v1.3 requires native passkey and App Review demo sign-in, in-app account deletion, working signed-in UGC moderation (report/block/delete), an accurate Android Privacy Policy, and a reproducible signed `.aab` export pipeline on top of the single shared Exact 3 codebase.

Proof: `bun test mobile/Autoradio3/` (including `native-auth.test.ts`), `python3 -I scripts/check-autoradio-native-boundary`, `python3 -I scripts/check-entries`, `python3 -I scripts/check-doc-standing`, `EXACT3=<pinned f8b8fc9bf6> bash mobile/Autoradio3/check-mobile.sh` (`web`, `ios`, `android` exit 0), static Web `regressions.mjs` and Chromium + WebKit `theme-check.mjs` PASS; signed `app.aab` exported via `build-play-aab.sh` and installed/verified on physical Moto G Stylus 5G 2023 (`ZY22H5K8QR`).

Replaced: Native Settings hiding the Account pane and iPhone-only wording in the public Privacy Policy.

Undo: `git revert` this commit.
