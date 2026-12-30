---
date: 2026-12-30
title: Add native verified podcast clip locating and offline Mesm voices to Exact 3 deck
class: orange
---

What: Added native verified podcast clip locating (`ClipFingerprint.{swift,kt}`, `ClipLocator.{swift,kt}`, `AndroidClipDecoder.kt` with HTTPS-only initial URL and redirect enforcement) and offline bundled Mesm studio voice synthesis (`MesmDeckVoice.{swift,kt}` running the compact Heart/Miles/Maeve/Hadley cast + natural `"auto"` cast rotation; iOS in dedicated-thread `JavaScriptCore`, Android in offscreen `WebView` bridged via `WebMessagePort` + `shouldInterceptRequest` synchronous XHR with zero `@JavascriptInterface` reflection and zero third-party native `.so` libraries) into `mobile/Autoradio3/deck/` (`local/autoradio-deck`). Extended `deck/module.contract` with `DeckItem.clipRecord`, `deckSample`, and `deckStopSample`; updated `stage-app.sh` to bundle `assets/mesm` and `assets/mesm-glue` via `app.json` `assets` on iOS and Android; wired `app.contract` and `app.ts` to send `kind="clip"` with `clipRecord` for fingerprint-qualified podcast clips, default native narration to `"auto"` (rotating compact cast), and play native Settings voice previews via `deckSample`/`deckStopSample`. Registered the 7 new voice/clip native files in `scripts/autoradio-native-voice-list.txt`.

Why: Exact 3 native builds previously used OS speech synthesis (`AVSpeechSynthesizer` / Android `TextToSpeech`) and had no native podcast clip locator or Settings voice preview, falling short of Exact 2's studio voice quality and verified clip playback required for v1.3 / Google Play Store.

Proof: `python3 -I scripts/check-autoradio-native-boundary` (`30/2760/12`, native boundary holds); `bun test mobile/Autoradio3/` passes (`179 pass, 0 fail` after rebasing onto `k26-reader-justify`); `EXACT3=<pinned f8b8fc9bf6> bash mobile/Autoradio3/check-mobile.sh` passes across `web`, `ios`, and `android`; static Web `regressions.mjs` and both Chromium and WebKit `theme-check.mjs` pass; physical Moto G Stylus 5G 2023 (`ZY22H5K8QR`) 33 MB APK (`exact-android-tool verify-hybrid` green) proved 841 ms cold-start offline Mesm WAV synthesis (`1.12 MB`), `PlaybackState=PLAYING(3)`, seamless prefetched auto-advance across 5 consecutive stories with background continuation after `KEYCODE_HOME`, and Settings -> Voice `Hadley` preview pausing Radio cleanly; iOS Simulator `Autoradio.app` compiled cleanly with bundled `assets/mesm` + `assets/mesm-glue` and launched on slim simulator `k26-w6-iphone`.

Replaced: OS-only speech synthesis fallback path for native `local/autoradio-deck` narration and Web-only Settings voice preview gating.

Undo: `git revert` this commit.
