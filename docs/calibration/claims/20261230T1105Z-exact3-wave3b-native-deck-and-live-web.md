---
id: 20261230T1105Z-exact3-wave3b-native-deck-and-live-web
recorded: 2026-12-30T11:05Z
who: lead
kind: delivery
p: 0.72
settle_by: 2026-12-31T11:05Z
evidence_source: GitHub Actions CI + Exact Web on lane/k26-native-deck, 1-seat DeepSeek review, and scripts/publish-exact3-web live Chromium + WebKit verification
status: settled
outcome: false
settled: 2026-12-30T13:49Z
brier: 0.5184
evidence: CI 52754429538, DeepSeek ACCEPT, and scripts/land succeeded (main=400c3a88df), and 400c3a88df deployed to https://choir.news/exact3/, but live Chromium theme-check.mjs still saw a 1-shot Paper dismissal pixel diff because promoting every inner field-contour>svg and field-strokes>svg individually let Chromium flip inner field-strokes>svg composited layer heights by 1 px across the first overlay dismissal (diagnosed via CDP LayerTree diff in Wave 4).
---
With `local/autoradio-deck` wired into `mobile/Autoradio3/app.contract` and
`stage-app.sh`, and `field-contour` + `field-strokes` `translateZ(0)` in
`package-web.mjs`, `lane/k26-native-deck` will pass GitHub Actions CI + Exact
Web, 1-seat DeepSeek review, and `scripts/publish-exact3-web` will exit 0 with
both live Chromium and live WebKit `theme-check.mjs` passing on
`https://choir.news/exact3/`.
