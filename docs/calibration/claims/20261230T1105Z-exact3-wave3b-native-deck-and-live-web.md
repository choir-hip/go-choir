---
id: 20261230T1105Z-exact3-wave3b-native-deck-and-live-web
recorded: 2026-12-30T11:05Z
who: lead
kind: delivery
p: 0.72
settle_by: 2026-12-31T11:05Z
evidence_source: GitHub Actions CI + Exact Web on lane/k26-native-deck, 1-seat DeepSeek review, and scripts/publish-exact3-web live Chromium + WebKit verification
status: open
---
With `local/autoradio-deck` wired into `mobile/Autoradio3/app.contract` and
`stage-app.sh`, and `field-contour` + `field-strokes` `translateZ(0)` in
`package-web.mjs`, `lane/k26-native-deck` will pass GitHub Actions CI + Exact
Web, 1-seat DeepSeek review, and `scripts/publish-exact3-web` will exit 0 with
both live Chromium and live WebKit `theme-check.mjs` passing on
`https://choir.news/exact3/`.
