---
id: 20261230T1013Z-exact3-wave3a-native-polish-and-web-compositor
recorded: 2026-12-30T10:13Z
who: lead
kind: delivery
p: 0.85
settle_by: 2026-12-31T10:13Z
evidence_source: GitHub Actions CI + Exact Web on lane/k26-shared-native and scripts/publish-exact3-web live Chromium + WebKit verification
status: settled
outcome: false
settled: 2026-12-30T10:35Z
brier: 0.7225
evidence: CI 52729345900 and local Web/Chromium/WebKit passed and c29d2ef553 deployed to https://choir.news/exact3/, but live Chromium theme-check.mjs failed on Paper dismissal (copies: 0, identical: false, 1-3/255 LSB on paper-field-1/2 field-contour>svg). Live A/B test proved promoting both field-contour>svg and field-strokes>svg restores identical: true.
---
With `transform: translateZ(0)` on `[data-testid^="paper-field-"] [data-testid="field-strokes"] > svg`
in `package-web.mjs`, plus `video.ts` lazy `fetch`, Android-only bundled Noto Serif,
and safe-area insets, `lane/k26-shared-native` will pass GitHub Actions CI + Exact Web
and `scripts/publish-exact3-web` will exit 0 with live Chromium and WebKit `theme-check.mjs`
both green on `https://choir.news/exact3/`.
