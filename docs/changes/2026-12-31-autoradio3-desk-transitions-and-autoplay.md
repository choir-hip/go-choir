---
date: 2026-12-31
title: Wire Autoradio desk transitions and native auto-play on launch in Exact 3
class: orange
---
Why: Owner testing of TestFlight 1.3 (520281) confirmed smooth playback with the offline `WKWebView` Mesm JIT engine, and surfaced two missing behaviors in Exact 3: (1) Autoradio was not playing DJ transitions between stories (the server-side Autoradio desk route `POST /api/autoradio/programme` was already live on `choir.news`, but `mobile/Autoradio3` only seeded raw Autopaper front stories and clips without requesting programme stretches), and (2) the native phone app waited in `Ready` instead of starting playback automatically on app open.

What:
- Added `mobile/Autoradio3/programme.ts` (staged across Web, iOS and Android via `mobile/Autoradio3/stage-app.sh`) and exported `fetchProgramme` from `mobile/Autoradio3/app.ts` to call `POST /api/autoradio/programme` (`cause: "extend"`) with strict schema validation (`request_id`, `cause`, `local_time`, `tz`, `candidates`, `ahead_titles`), owner and active interactive computer verification (`/auth/session` + `/api/compute/status` + `X-Choir-Computer`), SSE decoding, `between` (`ahead:N` / `<stretch_id>.s<n>`) resolution, and orphan-transition pruning.
- Wired `programmeReply`, `extendProgramme`, `settleProgramme`, and `forgetProgramme` in `mobile/Autoradio3/app.contract` to request stretches ahead of playback for signed-in listeners (gated on `deckPlayedSeq > 0` on native so cold-start playback is never delayed by the JS worker), splice desk-authored `transition`, `story`, and `podcast_clip` tracks into the queue, prune broken transitions on skip/remove/reorder, speak `desk:` segments directly without title prefixing on both native (`deckItemOf`) and Web (`verifiedCut`), and clear desk segments on sign-out/account switch.
- Enabled native-only auto-play on app open in `seedNow` (`page.platform != "web" && !autoPlayedOnLaunch && !policyOpen && page.visibilityState != "hidden"`), keeping Web at `Ready` so browser autoplay rules and Web E2E suites stay intact.
- Added unit tests in `mobile/Autoradio3/programme.test.ts` covering request schema, SSE decoding, `between` resolution and orphan pruning, queue splicing, owner/computer fail-closed checks, and contract/staging guards.

Replaced: Raw Autopaper-only queue in Exact 3 with no desk transitions and manual-only initial playback on native launch.

Proof: `bun test mobile/Autoradio3/`, `mobile/Autoradio3/check-mobile.sh`, repo gates (`check-entries`, `check-doc-standing`, `check-autoradio-native-boundary`), packaged Web Playwright checks (`landing-check.mjs`, `front-check.mjs`), iOS Swift 6 simulator build, and TestFlight 1.3 (520282) validation and upload. Physical iPhone confirmation pending.

Undo: `git revert` this commit and distribute a replacement TestFlight build.
