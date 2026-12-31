---
date: 2026-12-30
title: Full-article sentence-streaming Mesm speech on Web, iOS, and Android
class: orange
---
What: Added shared full-article speech extraction and sentence-streaming chunking (`mobile/Autoradio3/story-speech.ts`), wired Web `createCutSource` (`cut.ts`) and `app.contract` to resolve full articles via the LRU `story-cache.ts` and stream chunk-by-chunk with a 2-chunk background lookahead, wired native iOS/Android `app.contract` + `app.ts` to resolve the current article and prefetch upcoming spoken queue articles, and implemented chunk-streaming Mesm synthesis + gapless playback (`AVQueuePlayer` in `Provider.swift`/`MesmDeckVoice.swift`, `MediaPlayer.setNextMediaPlayer` in `Deck.kt`/`MesmDeckVoice.kt`) with cumulative scrubber timing, cross-chunk `±15s` seek, and full temp WAV cleanup.
Why: Playing any non-clip story (including tapping Listen in the Story Viewer) previously spoke only the 1-paragraph `title. dek` summary and synthesized speech into a single monolithic WAV up front, which would stall for 10–25 seconds on a full article instead of starting in under a second.
Proof: Verified locally in lane `k26-full-story-streaming-speech` via `bun test mobile/Autoradio3/` (including `story-speech.test.ts`), `check-mobile.sh` (`web`, `ios`, `android`), Web build + `package-web.mjs` + `regressions.mjs` (including multi-chunk full-article streaming regression) + Chromium & WebKit `theme-check.mjs`, Swift/Kotlin compile checks, and repo gates (`check-entries`, `check-doc-standing`, `check-autoradio-native-boundary`).
Replaced: Truncated `title. dek` narration and single-WAV up-front Mesm synthesis across Web, iOS, and Android.
Undo: Revert this commit.
