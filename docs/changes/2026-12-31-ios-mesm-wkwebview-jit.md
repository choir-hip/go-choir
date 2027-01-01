---
date: 2026-12-31
title: Run iOS Mesm voice synthesis in offline WKWebView WebContent JIT with JSContext fallback
class: orange
---
Why: Physical iPhone testing on TestFlight 1.3 (520280) at 1.6x playback speed still hit 5–10 s `"Starting playback…"` stalls between stories. Benchmarking `MesmDeckVoice.swift` proved that in-process `JavaScriptCore` (`JSContext`, no JIT on iOS under W^X) runs Mesm WASM in LLInt interpreter mode: Phonon voices (`miles`, `maeve`, `hadley`) took 11–27 s cold and 5.1–8.0 s warm per ~4.5 s sentence (1.15–1.80× slower than real time), burning ~60× excess CPU/heat. In Apple's `WKWebView` (`WebContent` JIT), the exact same unmodified `mesm.bundle.js` runs Heart in 28 ms (175× real-time) and Phonon in 92 ms (48× real-time, 458–498 ms cold voice switch).

What:
- Added an offline, non-persistent `WKWebView` primary engine (`MesmWebViewEngine`) to `mobile/Autoradio3/deck/apple/MesmDeckVoice.swift`, served strictly via a custom `WKURLSchemeHandler` (`mesm://local/...`) with CSP `default-src 'none'; script-src 'unsafe-inline' 'wasm-unsafe-eval' mesm:; connect-src mesm:;` and navigation policy denying all external origins, priority-serialized so voice previews preempt streaming sentences.
- Preserved the in-process `JSContext` thread as an automatic fallback when `WebContent` terminates or exceeds its watchdog timeout (e.g., if suspended in background), re-enabling `WKWebView` on foreground return, and stopped wiping `JSContext` on cancellation when `__mesmBusy` is already false.
- Scaled streaming buffer watermarks (`30s` / `16s`) and next-story prefetch lead (`22s`) in `mobile/Autoradio3/deck/apple/Provider.swift` by `max(1.0, rate)` (waking demand on speed changes), emitted estimated duration immediately on `startStreamingSpeech`, and closed two interruption/config-change edge cases noted in prior review.
- Updated `docs/reference/MESM-TTS.md` with measured `JSContext` vs `WKWebView` benchmarks and architecture.

Replaced: In-process `JSContext`-only iOS Mesm synthesis and fixed-second (rate-unaware) buffer/prefetch thresholds.

Proof: Apple Silicon `WKWebView` benchmark with strict offline CSP (`heart` 28 ms warm / 178 ms cold; `miles`/`maeve`/`hadley` 92 ms warm / 458–498 ms cold), `bun test mobile/Autoradio3/` (249 pass), `mobile/Autoradio3/check-mobile.sh`, iOS Swift 6 simulator build, and TestFlight 1.3 (520281) validation and upload. Physical iPhone confirmation pending.

Undo: `git revert` this commit and distribute a replacement TestFlight build.
