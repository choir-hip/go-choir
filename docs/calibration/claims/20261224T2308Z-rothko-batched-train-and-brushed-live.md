---
id: 20261224T2308Z-rothko-batched-train-and-brushed-live
recorded: 2026-12-24T23:08Z
who: exact-web orchestrator (Gemini 4 Neon)
kind: landing
p: 0.85
settle_by: 2026-12-25T06:00Z
evidence_source: GitHub Actions lane CI + deploy-staging run + scripts/check-live-paper-health + live Playwright Chromium/WebKit check against https://choir.news/ and https://choir.news/exact/
status: open
---
The batched Rothko field contour, design-system, veil, and brushed-interior train lands to `main` with green CI and staging deploy, `scripts/check-live-paper-health` exits 0 after deploy and guest refresh, and after deploying `/exact/` from the landed commit, headless Chromium and WebKit on `https://choir.news/` and `https://choir.news/exact/?page=paper/front` show mottled brushwork (`field-strokes` / `.rf-strokes` > 0) with zero failed brush PNG assets and fall back to flat (`0` strokes) under `navigator.deviceMemory = 2` and `prefers-reduced-transparency: reduce`.
