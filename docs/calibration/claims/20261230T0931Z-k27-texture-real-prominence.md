---
id: 20261230T0931Z-k27-texture-real-prominence
recorded: 2026-12-30T09:31Z
who: lead
kind: landing
p: 0.85
settle_by: 2026-12-31T00:00Z
evidence_source: GitHub Actions CI on lane/k27-texture-real-prominence, scripts/check-live-paper-health, and Paper world-machine prominence events after deploy
status: open
---
Deploying `k27-texture-real-prominence` (removing the synthetic 4-horizon 0.5 default prominence ladder, excluding historical `default` events from scoring, pinning `textureowner.Handler.storyProminence` to the published revision, and updating `texture.yaml` v13) passes full CI on `lane/k27-texture-real-prominence`, passes `scripts/check-live-paper-health` after deploy, emits zero new `default` prominence events on Paper, and produces non-uniform writer-declared `prominence_horizons` across newly published stories.
