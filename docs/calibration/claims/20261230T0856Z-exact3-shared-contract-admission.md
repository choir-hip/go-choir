---
id: 20261230T0856Z-exact3-shared-contract-admission
recorded: 2026-12-30T08:56Z
who: lead
kind: delivery
p: 0.85
settle_by: 2026-12-31T08:56Z
evidence_source: GitHub Actions Exact Web + CI runs on lane/k26-shared-contract and live /exact3/ theme-check in Chromium and WebKit
status: settled
settled: 2026-12-30T10:13Z
outcome: false
evidence: GitHub Actions CI (52721092132) and Exact Web (52721092117) and local static Chromium+WebKit passed on f660156d33, and f660156d33 deployed to /exact3/, but live Chromium theme-check.mjs failed desktop Paper pixel equality after Simplex dismissal (copies:0, identical:false; 1-3/255 LSB compositing shift on field-strokes > svg).
brier: 0.7225
---
Single-source `mobile/Autoradio3/app.contract` with cross-platform SVG viewBoxes,
positioned ornament boxes, padded Simplex viewport, and CSS custom-property
Web layout rules will pass GitHub Actions CI + Exact Web and verify cleanly
on live `https://choir.news/exact3/` in both Chromium and WebKit without
Web visual or functional regression.
