---
id: 20261217T0426Z-k12-autoradio-testflight-batch1-lands-and-archives-cleanly
recorded: 2026-12-17T04:26Z
who: K12 Neon orchestrator
kind: landing
p: 0.7
settle_by: 2026-12-19T12:00Z
evidence_source: GitHub Actions CI runs on main for A1-A4, Exact test/contract-build output, locked Swift package test output, scripts/gates, staging proof for podcast clips, and locked iOS Release archive exit status on this Mac
status: settled
settled: 2026-12-17T07:15Z
outcome: true
brier: 0.09
evidence: A1 (382c20c27, CI 49986198198/49988242875, live node-b corpusd HTTP 200 3 seekable clips + node-a siterelay 8086 relay verified), A2 (c74ee4139, CI 49981060032), A3 (6ff506514, CI 49983297324/49985262257), and A4 (e787bd4d7, CI 49992985761/49994907729, 2-seat review approved) all landed on origin/main and deployed to staging. Full bun test on e787bd4d7 passed 2160/2160 (117 files), exact.mjs contract build exited 0, scripts/gates --ci passed (native boundary 30/2760/12 unchanged, native-stores holds), AutoradioModelsTests 31/31 + DiagnosticsCollectorTests 6/6 + DownloadDoorTests 34/34 passed (MailSealTests/testK3 skipped on headless Keychain prompt), and qa-mac built verified signed iOS Release archive /Users/wiz/.cache/autoradio-store/Autoradio-1-1.0-504423.ipa (44M, Exact pin 0aaf1c792, FluidAudio rebuilt for iPhoneOS 27.3 SDK, check-store-ipa.py archive-store + upload-store exit 0).
---
Mission K12 stations A1 (podcast clips end-to-end), A2 (radio citation-mark stripping), A3 (measured content loading and Exact turn-budget improvements), and A4 (persisted Exact ring-buffer telemetry + playback-loop detector + authenticated Choir Files upload + minimal native MetricKit/AVAudioSession reporter) all land cleanly on origin/main with passing CI, Exact web/unit tests, Swift package tests, and scripts/gates, and A5 produces a cleanly compiled iOS Release archive on this Mac ready for internal TestFlight Build 1. Probability is tempered to 0.70 primarily because mobile/exact.pin (0aaf1c792) is marked read-not-built in docs/reference/EXACT.md and the Release archive may surface upstream Exact seam issues.
