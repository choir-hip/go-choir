---
id: 20261230T1013Z-exact3-wave3a-native-polish-and-web-compositor
recorded: 2026-12-30T10:13Z
who: lead
kind: delivery
p: 0.85
settle_by: 2026-12-31T10:13Z
evidence_source: GitHub Actions CI + Exact Web on lane/k26-shared-native and scripts/publish-exact3-web live Chromium + WebKit verification
status: open
---
With `transform: translateZ(0)` on `[data-testid^="paper-field-"] [data-testid="field-strokes"] > svg`
in `package-web.mjs`, plus `video.ts` lazy `fetch`, Android-only bundled Noto Serif,
and safe-area insets, `lane/k26-shared-native` will pass GitHub Actions CI + Exact Web
and `scripts/publish-exact3-web` will exit 0 with live Chromium and WebKit `theme-check.mjs`
both green on `https://choir.news/exact3/`.
