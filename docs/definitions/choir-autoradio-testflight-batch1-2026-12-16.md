---
definition_version: 7
readiness: reviewed
authority: 'the owner, 2026-12-16: "note, we still havent gotten the podcast fixes onto my phone; so theyre not on testflight or app store either. indeed, since app goes through review, i want to batch a bunch of changes. theres that, and other fixed needed. some, to speed up the loading of content, i recall trying and failing to do. others, which involve bugs that cause playback loops or crashes, are hard to describe and will require using-with-telemetry and/or reporting crash logs." and "spin up a dedicated Autoradio mission & Neon orchestrator".'
review:
  reviewer: owner (2026-12-16 explicit direction to spin up dedicated Autoradio TestFlight Batch 1 mission)
  frozen_ref: 259a7d975
  verdict: accept
  evidence_ref: docs/definitions/choir-campaign-2026-11-27.md
start:
  captured_at: 2026-12-17T04:26Z
  source:
    canonical_ref: origin/main 259a7d975
    deploy_identity: 'staging node-b and node-a on c170263001470679805a7025e9fa7d962e308edd (verified HTTP 200 via https://choir.news/health)'
  what_is_true_now:
    - 'Autoradio 1.0 (build 473021 from 16f04df4d) was submitted to App Review on 2026-11-25; subsequent podcast-clip fixes and improvements have not yet reached TestFlight or the owner''s phone.'
    - 'Server-side podcast clip lookup on a second site landed in 26c8e1768 (corpusd /internal/platform/published/podcast-clips), while client-side Exact clip forwarding/resolution sits on held WIP branch k7-clips-deck (c25e809f1) and origin/main radio-writer.ts still has look.clip = () => undefined.'
    - 'Radio sentences displayed on air and handed to TTS still leak citation markers ([1], [2]) or leave stray spaces before punctuation (docs/problems/the-radio-shows-citation-marks-and-seems-to-speak-them-2026-12-10.md).'
    - 'Content loading waterfalls and Exact 100ms turn-budget overruns remain partially mitigated by raised turnBudgets (400ms/1000ms) rather than eliminated at the hotspots (docs/problems/turns-run-over-exacts-100-ms-budget-and-are-dropped-2026-11-28.md, docs/problems/phone-pages-stall-placard-2026-11-24.md).'
    - 'Autoradio lacks a persisted playback/loading ring-buffer telemetry log, automatic playback-loop detector, and MetricKit crash/hang diagnostic upload to the user''s own Choir computer for dogfooding elusive loops and crashes on-device.'
    - 'The lead''s single Exact checkout at /Users/wiz/Dev/go-choir/.lane/trees/qa-mac/mobile/.exact-src matches mobile/exact.pin (0aaf1c7924f8e912208c3bc02447da2c58ce5e30).'
  worktrees:
    - path: /Users/wiz/Dev/go-choir
      status: unknown
      class: user_wip
      owner: primary checkout
      touch: forbidden
      recovery: never commit or dirty the primary checkout; run worker lanes in isolated worktrees
    - path: /Users/wiz/.t3/worktrees/go-choir/t3-1cb5603b-906148c7e63f7b50
      status: clean
      class: goal_candidate
      owner: K12 Neon orchestrator
      touch: goal_owned
      recovery: orchestrator worktree on t3/autoradio-testflight-batch1
    - path: /Users/wiz/Dev/go-choir/.lane/trees/qa-mac/mobile/.exact-src
      status: clean
      class: shared_readonly
      owner: lead Mac build tree
      touch: read_only
      recovery: shared EXACT2 checkout; native builds and Swift package tests serialize through ~/.cache/autoradio-mac-build.lock
finish:
  deliver: Ship a clean, verified TestFlight Build 1 candidate on origin/main containing end-to-end podcast clips, clean citation-free radio display and speech, measurably faster content loading and turn durations in Exact, persisted playback/loading ring-buffer telemetry with loop detection and native MetricKit crash/hang reporting uploaded to the owner's own Choir computer, and a cleanly compiled iOS Release archive ready for internal TestFlight distribution.
  artifact: Landed and CI-verified stations A1-A4 on origin/main (plus staging proof for any server changes), passing Exact contract/web/unit tests, Swift package tests, scripts/gates, measured before/after loading timings, and a verified iOS Release archive + TestFlight upload readiness report in A5.
  acceptance:
    - action: verify podcast clips end-to-end across Exact radio-writer/clips and server programme route (including second-site corpusd path) via unit/contract tests, lane CI, and staging proof
      proves: podcast clips offered by the server and phone resolve into deck Podcast entries cleanly without 403 or silent drop
      evidence_class: CI + Exact tests + staging proof
    - action: verify radio citation stripping across displayed on-air sentences and TTS text with regression tests covering nested, multiple, and punctuation-adjacent markers
      proves: Autoradio neither displays nor speaks raw citation markers or dangling spaces before punctuation while preserving canonical citation metadata
      evidence_class: CI + Exact unit/contract tests
    - action: measure before/after content loading waterfalls and Exact turn durations across radio, paper, files, and podcasts loaders in reproducible tests
      proves: real loading hotspots and single-turn spikes are measurably reduced in Exact without breaking offline or cache semantics
      evidence_class: CI + measured benchmark/test output in change log
    - action: verify persisted Exact playback/loading ring buffer (~500 events), loop-anomaly detector, authenticated upload to Reports/autoradio-diag-<timestamp>.json on the user's computer, and thin native MetricKit + AVAudioSession reporter via Exact and Swift package tests + 2-seat review
      proves: on-device dogfooding captures crash/hang payloads and lead-up playback traces privately on the owner's own Choir computer with zero third-party SDKs and strict native boundary compliance
      evidence_class: 2-seat review + CI + Exact & Swift package tests
    - action: run scripts/gc-build-output, full Exact/Swift/repo gates on origin/main, and an iOS Release build/archive behind ~/.cache/autoradio-mac-build.lock, plus check non-interactive TestFlight upload readiness
      proves: TestFlight Build 1 compiles and archives cleanly at mobile/exact.pin with exact upload command or explicit credential blocker identified
      evidence_class: locked Mac build/archive output + repo gates
  rollback: Each station A1-A4 lands as an independent reviewed commit on origin/main and reverts cleanly via git revert. Diagnostic uploads write only ordinary user files under Reports/ and leave no irreversible server schema or account state.
  landing:
    required: true
    environment: staging
    required_receipts: [pushed_commit, ci, deploy, environment_identity, deployed_acceptance]
value:
  better_means: Owner dogfooding on internal TestFlight immediately gets podcast clips on the deck, clean spoken and displayed radio copy, snappier content loading with fewer Exact turn overruns, and actionable persisted playback-loop and MetricKit crash reports straight to their Choir computer to unlock Build 2 for App Store review.
  goodharting_would_be: Adding UI or telemetry business logic in Swift instead of Exact; bumping turnBudgets without measuring and fixing real loading hotspots; stripping citations with a naive regex that leaves double spaces or eats real bracketed numbers; uploading telemetry unauthenticated or with secrets/private note text; skipping review seats; or submitting to App Store Review automatically.
homotopy:
  realism_axis: Fix known ship blockers in Exact + server (A1 podcast clips, A2 citations, A3 loading speed) -> add persisted playback/loop telemetry + minimal native MetricKit/AVAudioSession diagnostic reporter (A4) -> verify full suite and compile Release archive for internal TestFlight dogfooding (A5).
boundaries:
  mutation_class: red (A4 touches authenticated upload and native bridge; A1 may touch server route; A2/A3 are orange; A0 is green)
  authority_sources:
    - 'Owner direction 2026-12-16: batch podcast fixes, content loading speedups, and playback-loop/crash telemetry + MetricKit reporting for TestFlight Batch 1 under a dedicated Neon orchestrator'
    - 'CLAUDE.md (Product: Exact-first rule, Review seats OpenCode DeepSeek + Claude Sonnet, Mac build lock and single build tree rules)'
    - 'docs/reference/EXACT.md (Exact runtime semantics, turn budgets, native boundary)'
  must_preserve:
    - 'Everything shared code can carry stays in Exact (mobile/AutoradioLab/); native Swift carries only platform-exclusive MetricKit and AVAudioSession seams with explicit reason headers beside each file'
    - 'No legacy Swift state migration when updating Exact pages'
    - 'Zero third-party telemetry/crash SDKs; diagnostic bundles contain zero tokens, secrets, or private note/mail body text and upload strictly to the authenticated user''s own computer'
    - 'Single Mac build lock (~/.cache/autoradio-mac-build.lock) and single Exact checkout (/Users/wiz/Dev/go-choir/.lane/trees/qa-mac/mobile/.exact-src); never run setup-exact.sh or build-lab.sh inside worker lanes'
    - 'Never submit to App Store Review automatically; internal TestFlight only after owner credential check'
    - 'Review policy: Seat 1 DeepSeek v4.1 Flash (opencode), Seat 2 Claude Sonnet 5.5 (claudeAgent); author never reviews; no Gemini 4 Hydrogen or OMP'
  excluded:
    - 'Submitting Build 1 to public App Store Review (Build 1 is internal TestFlight dogfooding first)'
    - 'Committing or dirtying /Users/wiz/Dev/go-choir primary checkout'
    - 'Running Xcode/simulator/native builds inside worker lanes'
  protected_surfaces:
    - 'Autoradio native boundary (scripts/check-autoradio-native-boundary, mobile/exact-package/, mobile/AutoradioKit/)'
    - 'Authenticated Choir Files upload / session boundary for diagnostic reports'
    - 'Autoradio programme route and second-site corpusd clip lookup'
stations:
  - id: A0
    name: Author and land K12 goal file, campaign entry, and calibration claim
    scope: Create docs/definitions/choir-autoradio-testflight-batch1-2026-12-16.md, register K12 (working) in docs/definitions/choir-campaign-2026-11-27.md preserving K9/K10/K11, precommit K12 calibration claim, pass doc/entry/goal gates, and land on origin/main.
    class: green
    review: none
    depends_on: []
    carrier: origin/main 679945cb8
    status: proved
  - id: A1
    name: Podcast clips end-to-end (k7-clips-deck + second-site lookup verification)
    scope: Inspect held k7-clips-deck (c25e809f1), server programme route (26c8e1768), and Exact radio-writer.ts/clips.ts/radio-bridge.ts; close any remaining server and Exact gaps so podcast clips reach the Autoradio deck reliably on both sites, test failure-list-first, review, land, and prove on staging.
    class: red
    review: 'two seats (Seat 1 DeepSeek v4.1 Flash + Seat 2 Claude Sonnet 5.5, both APPROVED + Security-Effect: none confirmed)'
    depends_on: [A0]
    carrier: origin/main 382c20c27 (lane CI 49986198198, main CI + staging deploy 49988242875; live node-b corpusd HTTP 200 with 3 seekable clips + node-a siterelay port 8086 relay verified)
    status: proved
  - id: A2
    name: Strip and normalize radio citation marks shown and spoken
    scope: Trace how paper stories enter the radio run sheet, on-air sentence display, and TTS payload in mobile/AutoradioLab/; strip/normalize citation markers without leaving dangling spaces or corrupting real bracketed text while preserving canonical citation metadata, test edge cases, review, and land.
    class: orange
    review: one seat (Seat 2 Claude Sonnet 5.5 APPROVED after B1/B2 fixes)
    depends_on: [A0]
    carrier: origin/main c74ee4139 (lane CI 49981060032)
    status: proved
  - id: A3
    name: Content loading speedups and Exact 100ms turn budget hotspots
    scope: Measure actual turn durations and content load waterfalls across radio, paper, files, and podcasts in Exact; fix concrete hotspots (redundant fetches, cache-first/SWR rendering, single-turn work splitting) with before/after measurements in tests and change log, review, and land.
    class: orange
    review: one seat (Seat 2 Claude Sonnet 5.5 APPROVED after B1/B2 + S13 sign-out isolation suite)
    depends_on: [A0]
    carrier: origin/main 6ff506514 (lane CI 49983297324, main CI 49985262257)
    status: proved
  - id: A4
    name: Persisted playback/loading ring-buffer telemetry and native MetricKit reporter
    scope: Build persisted ~500-event ring buffer, playback-loop anomaly detector, lap/HTTP latency logger, and authenticated Send Diagnostic Report upload to Reports/autoradio-diag-<timestamp>.json in Exact; add minimal native Swift MetricKit (MXMetricManagerSubscriber) and AVAudioSession interruption/route/reset collector with documented platform-only reason; pass Exact + Swift tests, 2-seat review, and land.
    class: red
    review: two seats (Seat 1 DeepSeek v4.1 Flash + Seat 2 Claude Sonnet 5.5, both APPROVED after iOS NSObject, route redaction, nested callStack, sign-out/cross-account upload, and force-flush/not_json fixes)
    depends_on: [A0]
    carrier: origin/main e787bd4d7 (lane CI 49992985761, main CI + staging deploy 49994907729)
    status: proved
  - id: A5
    name: TestFlight Build 1 verification, Release archive, and upload readiness
    scope: Run full Exact tests, Swift package tests, and scripts/gates on origin/main after A1-A4 land; run scripts/gc-build-output and compile an iOS Release archive behind ~/.cache/autoradio-mac-build.lock; verify non-interactive App Store Connect / TestFlight upload readiness without submitting to App Store Review.
    class: yellow
    review: none
    depends_on: [A1, A2, A3, A4]
    carrier: qa-mac archive /Users/wiz/.cache/autoradio-store/Autoradio-1-1.0-504423.ipa (version 1.0, build 504423, ExactAppCommit e787bd4d713a clean)
    status: proved
decisions_for_the_owner:
  - id: K12-D1
    question: If App Store Connect API credentials or 2FA are required to upload Build 1 to internal TestFlight, should the owner run the final upload command or supply the API key?
    why: Uploading a signed archive to App Store Connect is an external publishing step that requires valid Apple credentials and should never submit to public App Store Review automatically.
    options: owner runs final upload command; owner supplies ASC API key for internal TestFlight upload only
    default: stop after verified Release archive and dry-run check if non-interactive ASC credentials are absent, reporting the exact single upload command
owner_rulings:
  - on: 2026-12-16
    decision: launch K12 Autoradio TestFlight Batch 1 under dedicated Neon orchestrator
    said: '"note, we still havent gotten the podcast fixes onto my phone; so theyre not on testflight or app store either. indeed, since app goes through review, i want to batch a bunch of changes. theres that, and other fixed needed. some, to speed up the loading of content, i recall trying and failing to do. others, which involve bugs that cause playback loops or crashes, are hard to describe and will require using-with-telemetry and/or reporting crash logs." and "spin up a dedicated Autoradio mission & Neon orchestrator"'
    read_as: 'Unpark Autoradio work into dedicated campaign mission K12 (Batch 1 for internal TestFlight dogfooding): A1 podcast clips end-to-end, A2 radio citation marks fix, A3 measured content loading and turn-budget speedups, A4 Exact ring-buffer/loop telemetry plus minimal native MetricKit/AVAudioSession crash/hang reporting to the user''s own Choir computer, and A5 Release archive + TestFlight readiness verification.'
now:
  status: complete
  slice: 'COMPLETE (A0-A5): A0 (679945cb8), A2 (c74ee4139), A3 (6ff506514), A1 (382c20c27), and A4 (e787bd4d7) all landed, passed CI, deployed to staging (Node B + Node A), and A5 produced verified signed iOS Release archive Autoradio-1-1.0-504423.ipa ready for owner internal TestFlight upload.'
  source_ref: origin/main e787bd4d7
  deploy_identity: 'staging node-b and node-a on e787bd4d713a4207583320cfe1a599e65e774806 (CI 49994907729, activated 2026-12-17T06:56:06Z, https://choir.news/health HTTP 200; autoputer/active_computers carried from 382c20c27)'
  candidate:
    id: Autoradio-1-1.0-504423.ipa
    state: archived_verified
    ref: origin/main e787bd4d713a4207583320cfe1a599e65e774806
    base: 0aaf1c7924f8e912208c3bc02447da2c58ce5e30
    digest: ExactAppCommit e787bd4d713a (clean)
    scope: [A1, A2, A3, A4, A5]
  conjecture:
    id: K12-C1
    calibration_claim: 20261217T0426Z-k12-autoradio-testflight-batch1-lands-and-archives-cleanly
    claim: Landing A1 (podcast clips), A2 (citation stripping), A3 (measured loading speedups), and A4 (persisted Exact ring-buffer telemetry + minimal native MetricKit/AVAudioSession reporter) passes all Exact, Swift, and repo gates on origin/main and produces a clean iOS Release archive ready for internal TestFlight Build 1 without violating the Exact-first native boundary.
    test: GitHub Actions lane/main CI, Exact contract/web/bun test suites, locked Swift package tests, scripts/gates (including check-autoradio-native-boundary), staging proof for server paths, and locked iOS Release build/archive output on the lead Mac build tree.
    edge: resource
    delta_o: Verify the real iOS Release archive on the lead Mac build tree at mobile/exact.pin 0aaf1c792 rather than stopping at Bun/web tests, and verify podcast clips live on staging.
    scope_if_supported: Autoradio TestFlight Build 1 candidate is verified, archived, and ready for owner on-device dogfooding to capture any remaining playback loops or crashes.
    status: supported
    evidence_refs:
      - docs/calibration/claims/20261217T0426Z-k12-autoradio-testflight-batch1-lands-and-archives-cleanly.md
      - docs/changes/2026-12-17-podcast-clips-reach-the-autoradio-deck.md
      - docs/changes/2026-12-17-strip-radio-citation-marks.md
      - docs/changes/2026-12-17-autoradio-content-loading-and-turn-speedups.md
      - docs/changes/2026-12-17-autoradio-playback-telemetry-and-metrickit.md
  decision:
    what: Execute K12 stations A0 -> parallel A1/A2/A3/A4 -> A5 Release archive & TestFlight readiness
    kind: architecture
    status: settled
    evidence_ref: docs/definitions/choir-autoradio-testflight-batch1-2026-12-16.md
    owner_ratification_ref: owner direction 2026-12-16
  belief:
    believed_state: 'All K12 stations (A0-A5) are complete on origin/main e787bd4d7. Exact pin 0aaf1c792 archived cleanly for iOS Release on qa-mac after rebuilding FluidAudio.xcframework for iPhoneOS 27.3 SDK. Native boundary holds at 30 files / 2760 lines / 12 names (ceiling unchanged) and native-stores gate passes with DiagnosticsCollector.swift registered as wiped. Autoradio-1-1.0-504423.ipa (44 MB) passed check-store-ipa.py archive-store and upload-store; ASC credentials in ~/.config/choir-ship/contact.env and altool 27.30.2 are ready for owner upload.'
    main_uncertainty: 'On-device Hermes timings, real iOS MetricKit crash/hang delivery, and live phone podcast clip playback/scrubbing will be confirmed during owner internal TestFlight dogfooding of Build 504423.'
    next_observation: 'Owner uploads Autoradio-1-1.0-504423.ipa to internal TestFlight via upload-store.sh and dogfoods on phone, sending Reports/autoradio-diag-*.json if any playback loop or crash occurs.'
  blocker_or_risk: 'None blocking Build 1 archive. Residuals: (1) MailSealTests/testK3TwoFirstUsesAtOnceShareOneKey hung waiting on headless macOS Keychain prompt during full swift test (all other AutoradioKitTests/AutoradioModelsTests passed, with 1 isolated rerun of DownloadDoorTests.testW5); (2) pre-existing exact.mjs test web baseline failures in paper.test.contract (6) and voices.test.contract (2) unchanged from base; (3) owner executes the one-command upload-store.sh step per K12-D1 (never auto-submitted to App Store Review).'
  next_action: 'Owner runs upload-store.sh for /Users/wiz/.cache/autoradio-store/Autoradio-1-1.0-504423.ipa (internal TestFlight only) and dogfoods Build 504423.'
receipts:
  - 'A0: origin/main 679945cb8d7009a8f60bac2cfe0e94080cbdb0a3'
  - 'A2: origin/main c74ee4139efc47c5d368026d3a76bc22bcd6bb8d (lane CI 49981060032)'
  - 'A3: origin/main 6ff5065141886df663a244fe52b1698e7d932061 (lane CI 49983297324, main CI 49985262257)'
  - 'A1: origin/main 382c20c2772b0fd0a926d271d07c31cedffdd0dc (lane CI 49986198198, main CI + staging deploy 49988242875; node-b corpusd HTTP 200 3 seekable clips + node-a siterelay 8086 relay verified)'
  - 'A4: origin/main e787bd4d713a4207583320cfe1a599e65e774806 (lane CI 49992985761, main CI + staging deploy 49994907729; 2-seat review APPROVED)'
  - 'A5: bun test 2160 pass / 0 fail (117 files), contract build exit 0, exact.mjs test web 43 pass / 8 pre-existing baseline failures, AutoradioModelsTests 31/31 + DiagnosticsCollectorTests 6/6 + DownloadDoorTests 34/34, signed Release IPA /Users/wiz/.cache/autoradio-store/Autoradio-1-1.0-504423.ipa verified by check-store-ipa.py archive-store and upload-store'
---

# K12 — Autoradio TestFlight Batch 1 (Podcast Clips, Citation Marks, Loading Speed & Playback/Crash Telemetry)

Standing: governing | kind: wanted | settled-by: owner direction 2026-12-16

## Why This Batch Exists

Autoradio 1.0 (`473021`) was submitted before podcast clips, radio citation cleanup, content loading optimizations, and structured playback/crash diagnostics landed. Because App Store submissions go through review, this mission batches the highest-leverage listener fixes together with zero-SDK, privacy-respecting diagnostics into **internal TestFlight Build 1** so the owner can dogfood on-device, catch any elusive playback loops or crashes with real lead-up traces and Apple `MetricKit` payloads, and follow up cleanly with Build 2 for App Store review.

## Architecture & Native Boundary

- **Exact (`mobile/AutoradioLab/`):** owns podcast clip forwarding and lookup (`A1`), citation-marker normalization for display and TTS (`A2`), content loading waterfalls, caching, and turn-budget work (`A3`), and the persisted ~500-event playback/loading ring buffer, playback-loop anomaly detector, diagnostic report formatter, and authenticated upload client to `Reports/autoradio-diag-<timestamp>.json` on the user's own Choir computer (`A4`).
- **Native Swift (`mobile/exact-package/apple/` / `mobile/AutoradioKit/`):** strictly limited to platform-only seams Exact cannot access — specifically `MetricKit` (`MXMetricManagerSubscriber` crash/hang `MXDiagnosticPayload`) and `AVAudioSession` interruption/route-change/media-services-reset events — with an explicit platform-only rationale header beside each native file.
