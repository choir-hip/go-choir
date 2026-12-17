---
date: 2026-12-17
title: Bump Autoradio 1 store version train from 1.0 to 1.1 for TestFlight uploads
class: orange
---
What: Raised `mobile/AutoradioLab/app.json` `"version"` from `"1.0"` to `"1.1"` (`CFBundleShortVersionString` via `EXACT_VERSION`).

Why: App Store Connect rejected TestFlight upload of build `504423` with errors `90186` and `90062` because train `1.0` was closed when Autoradio `1.0` was approved on the App Store on 2026-11-25; `1.1` is the next release train in `docs/big-picture.md`.

Proof: `sh mobile/scripts/test-app-identity.sh`, `bun test store-build.test.ts` in `mobile/AutoradioLab`, repo doc gates, signed iOS Release archive `1.1` via `archive-store.sh`, and live `upload-store.sh` upload to App Store Connect / TestFlight.

Replaced: Closed `"1.0"` train in `mobile/AutoradioLab/app.json`.

Undo: Revert this commit to restore `"version": "1.0"` in `mobile/AutoradioLab/app.json`.
