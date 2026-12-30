---
id: 20261230T1438Z-exact3-wave4-retire-fork-and-live-paper
recorded: 2026-12-30T14:38Z
who: lead
kind: delivery
p: 0.90
settle_by: 2026-12-31T14:38Z
evidence_source: GitHub Actions CI on lane/k26-retire-fork, 1-seat DeepSeek review, and scripts/publish-exact3-web live Chromium + WebKit verification
status: open
---

After landing Wave 4 (`contain:paint;transform:translateZ(0)` on desktop Paper
`field-contour` and `field-strokes`, retiring `mobile.contract`/patches, and
enforcing the boundary in `scripts/check-autoradio-native-boundary`) and
deploying to `https://choir.news/exact3/`, `lane/k26-retire-fork` will pass CI
and 1-seat DeepSeek review, and live `theme-check.mjs` on
`https://choir.news/exact3/` will pass both Chromium (`Paper dismissal { copies:
0, identical: true }`) and WebKit with 0 failures.
