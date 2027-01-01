---
date: 2026-12-31
title: Eliminate iOS voice segment pauses, background audio drops, and thermal load
class: orange
---
Why: Physical iPhone testing on TestFlight 1.3 (520279) showed noticeable pauses between spoken phrases even with the screen off, occasional loss of audio playback and lock-screen controls when switching to other apps, and noticeable device warmth. Four substrate defects combined: (1) `MesmDeckVoice.swift` and `MesmDeckVoice.kt` passed chunk-local sentence indices to `joinSentence`, leaving untrimmed trailing + leading silence at every chunk boundary; (2) iOS `Provider.swift` played 2–3 sentence WAV files through `AVQueuePlayer` (which adds 150–400 ms inter-item gaps, stalls on coarse 3-sentence batch waits, and lets iOS suspend background audio when output pauses or `MPNowPlayingInfoPropertyPlaybackRate` drops to 0 during transitions); (3) streaming synthesis ran unthrottled to EOF at 100% CPU even when paused or buffered minutes ahead; and (4) `SimplexMark` ran `every(frame, frameStep)` forever when idle or playing, locking iOS ProMotion `CADisplayLink` at 120 Hz.

What:
- Replaced `AVQueuePlayer` for iOS Mesm streaming speech in `mobile/Autoradio3/deck/apple/Provider.swift` with sample-accurate gapless `AVAudioEngine` + `AVAudioPlayerNode` + `AVAudioUnitTimePitch` (24 kHz mono), streaming one sentence per WAV segment, keeping the engine continuously running across sentence seams, brief waits, and story transitions, observing `AVAudioEngineConfigurationChange` and `AVAudioSession.mediaServicesWereResetNotification`, updating `MPNowPlayingInfoCenter.default().playbackState`, and resuming interruptions whenever `current != nil`.
- Fixed `joinSentence` in both `MesmDeckVoice.swift` and `MesmDeckVoice.kt` to use global article sentence indices (and passed `totalSentences` for chunk-0 prefetch), checked `__mesmBusy` before sleeping in `pump()`, and added sliding-window synthesis backpressure (24 s high-water / 14 s low-water + pause gating + <= 20 s remaining next-story prefetch) on both iOS and Android.
- Updated `SimplexMark` in `mobile/Autoradio3/app.contract` so only the transient launch splash uses `every(frame, frameStep)`, playback ticks at 20 Hz (`every(50, frameStep)`), short tray/settle transitions run at 30 Hz for 550 ms, and idle settles cleanly to `tRest()` at 0 Hz.

Replaced: `AVQueuePlayer` chunk playback, chunk-local `joinSentence` indices, unthrottled EOF synthesis, and permanent 120 Hz `SimplexMark` ticking.

Proof: `bun test mobile/Autoradio3/` (248 pass), `mobile/Autoradio3/check-mobile.sh` (Web, iOS, Android + `exact test app.contract`), Playwright `landing-check.mjs` + `regressions.mjs` (launch SimplexMark), iOS simulator build compile-checking Swift 6 `Provider.swift` + `MesmDeckVoice.swift`, and TestFlight 1.3 (520280) validation and upload. Physical iPhone confirmation pending.

Undo: `git revert` this commit and distribute a replacement TestFlight build.
