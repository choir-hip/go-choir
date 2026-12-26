---
id: 20261226T0513Z-vis-2-image-forecasts
recorded: 2026-12-26T05:13Z
who: vis-2-builder
kind: landing
p: 0.75
settle_by: 2026-12-28T12:00Z
evidence_source: staging scripts/status-podcast-discourse --ssh node-b showing image_forecasts_total > 0 and image_forecasts_settled > 0 after Research and Texture runs call choir.ForecastImage and Texture selects/refuses story images on deployed VIS-2
status: open
---
Once VIS-2 (`choir.image_forecast` four-stroke image forecasts & non-author outcome settlement) is reviewed, merged to `origin/main`, and deployed to staging, by 2026-12-28T12:00Z `scripts/status-podcast-discourse --ssh node-b` reports `image_forecasts_total > 0` and `image_forecasts_settled > 0` (from Research forecasts settled by Texture's non-author decision and/or external verifier/management settlement), with zero self-settled Texture forecasts.