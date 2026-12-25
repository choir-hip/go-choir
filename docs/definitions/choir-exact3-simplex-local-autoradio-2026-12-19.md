---
definition_version: 7
readiness: executable
authority: 'owner roadmap ruling 2026-12-19: "Android is on hold until marketing readiness"; product sequence to marketing starts with Exact 3 cutover + continuous persistent GPU Simplex (simplex.bin cross-launch state), onboarding and on-device model configuration streamlining, then signed-out / no-Choir-computer local voice turns and retrieval. Superseded in part by owner ruling 2026-12-25: Android is no longer parked; it ships on Exact 2 first (Play Store) then migrates to Exact 3; Exact 3 cutover proceeds Web then iOS in parallel.'
review:
  reviewer: none (owner roadmap ruling 2026-12-19 is the authority; station authored as docs-only registration)
  frozen_ref: none
  verdict: none
  evidence_ref: docs/definitions/choir-campaign.md
start:
  captured_at: 2026-12-19T00:00:00Z
  source:
    canonical_ref: origin/main b9c5da329
    deploy_identity: 'unknown in this docs-only lane; last recorded staging node-b and node-a on e787bd4d7'
  what_is_true_now:
    - 'Owner ruling 2026-12-19: Android is on hold until marketing readiness. Immediate cutover work proceeds on Exact 3 for iOS and Web only.'
    - 'Autoradio Build 12 (`1.1 (507362)`) from origin/main `b9c5da329` is shipped to TestFlight as the baseline.'
    - 'A signed-out voice turn that completes on the phone alone with no Choir computer is not built; turns still depend on account/server paths (TurnGate.swift, POST /api/autoradio/turns, POST /api/system1/judgments).'
    - 'Continuous persistent GPU Simplex carrying state across launches in `simplex.bin` is not built.'
    - 'Android (4 of 28 journeys proved) is parked; no Android work runs in this track.'
    - 'CORRECTION 2026-12-25: Android is no longer parked. It ships on Exact 2 first to the Play Store (exact2-release pin 69f7664971 lane, armv7 A13 spike succeeded, Motorola arm64 lab build, combined AAB lane) then migrates to Exact 3 later. Exact 3 upstream main is a disjoint rewrite; Web is portable via modules app-sources, iOS needs a Phase 0 Design A/B spike; Play Console/$25 is owner-side. See docs/design/choir-work-plan-2026-12-25.md.'
  worktrees:
    - path: /Users/wiz/Dev/go-choir
      status: unknown
      class: user_wip
      owner: primary checkout
      touch: forbidden
      recovery: never commit or dirty the primary checkout; work only in isolated lanes
    - path: /Users/wiz/.t3/worktrees/go-choir/t3-fa66e676-3913a1feae31a94d
      status: clean
      class: goal_candidate
      owner: roadmap campaign update lane
      touch: goal_owned
      recovery: docs-only plan/campaign lane; commit here, do not push origin/main from this brief
finish:
  deliver: 'Autoradio runs Exact 3 on Web and iOS (Android ships on Exact 2 first, then migrates to Exact 3 later) with continuous persistent GPU Simplex state (`simplex.bin`) across launches, streamlined onboarding and on-device model configuration, and signed-out local voice turns plus retrieval with no Choir computer.'
  artifact: 'Exact 3 iOS+Web cutover commits, persistent GPU Simplex `simplex.bin` cross-launch implementation and tests, streamlined onboarding/model-configuration flow, signed-out local turn/retrieval path with optional state carry into a Choir computer, locked iOS TestFlight build, and staging/device receipts.'
  acceptance:
    - action: cut iOS and Web to Exact 3 at the pinned Exact revision, pass contract/web/bun tests and CI, and build a locked iOS Release archive
      proves: Autoradio runs the Exact 3 cutover on Web and iOS while Android stays on Exact 2 until its later migration
      evidence_class: CI + Exact test suites + locked Mac archive
    - action: run a multi-launch device trace proving continuous persistent GPU Simplex state in `simplex.bin` survives cold launches and foreground/background transitions without corrupting or stalling playback
      proves: persistent GPU Simplex state is continuous across launch boundaries on device
      evidence_class: on-device trace proof + Exact/native tests
    - action: dogfood a fresh signed-out onboarding run and verify on-device models configure while the interview talks without blocking manual setup
      proves: onboarding and on-device model configuration are streamlined
      evidence_class: device acceptance run + Exact/UI tests
    - action: run signed-out voice turns and retrieval with no Choir computer and verify local state carries when an account/computer is later attached
      proves: a free listener gets local voice turns and retrieval with no computer, and later state carry preserves local history
      evidence_class: device proof + server/Exact tests
  rollback: 'Docs registration reverts by reverting this commit. Each implementation station lands independently with review and CI and reverts cleanly by git revert; `simplex.bin` is an additive versioned local cache with fallback, never a migration of existing user state.'
  landing:
    required: true
    environment: staging
    required_receipts: [pushed_commit, ci, deploy, environment_identity, deployed_acceptance]
value:
  better_means: 'A listener gets the shared Exact 3 app on iOS and Web with continuous GPU Simplex state across launches, frictionless onboarding/model setup, and voice turns plus retrieval that work signed out with no Choir computer.'
  goodharting_would_be: 'Adding logic in native Swift instead of Exact; claiming `simplex.bin` persistence without a multi-launch device trace; faking signed-out turns with a server round trip; reopening Android; or calling a local web test a device acceptance.'
homotopy:
  realism_axis: 'Exact 3 iOS+Web cutover -> continuous persistent GPU Simplex (`simplex.bin`) -> streamlined onboarding and on-device model configuration -> signed-out / no-Choir-computer local voice turns and retrieval with state carry.'
boundaries:
  mutation_class: 'red (implementation stations touch GPU/voice native seams and signed-out turn paths; this docs station is green)'
  authority_sources:
    - 'Owner roadmap ruling 2026-12-19: Android on hold until marketing readiness; refined product sequence to marketing'
    - 'AGENTS.md (phone app is Exact; only voice and platform-exclusive seams are native; no legacy Swift state migration)'
    - 'docs/big-picture.md and docs/definitions/choir-campaign.md'
  must_preserve:
    - 'Everything shared code can carry stays in Exact; native code only for voice and platform-exclusive GPU/audio seams with a reason beside each file'
    - 'A page moved to Exact starts fresh; no legacy Swift state migration'
    - 'No cloud voice models; signed-out turns and retrieval run locally with no Choir computer'
    - 'Android ships on Exact 2 first then migrates to Exact 3 (owner 2026-12-25); do not fork Web/iOS back onto Exact 2 polish'
    - 'One Mac native build at a time through ~/.cache/autoradio-mac-build.lock; worker lanes never run native builds or setup-exact.sh/build-lab.sh'
    - 'Never submit to App Store Review automatically'
  excluded:
    - 'Android Exact 3 migration before the Exact 2 Play release ships; Android Play prep runs in its own track'
    - 'Cloud voice models or requiring a Choir computer for a free listener turn'
    - 'Takes/social distribution (K16), Autoradio desk learning (K14), and sparse beats/media services (K15/K16)'
  protected_surfaces:
    - 'Autoradio native boundary (scripts/check-autoradio-native-boundary, mobile/exact-package/, mobile/AutoradioKit/)'
    - 'Exact pin, shared build tree, and Mac build lock'
    - 'Signed-out turn/retrieval path and local state store'
stations:
  - id: E0
    name: Author and land K13 goal file, campaign entry, and big-picture amendment
    scope: Register K13 in docs/definitions/choir-campaign.md and record the 2026-12-19 roadmap and Android-on-hold ruling in docs/big-picture.md; pass doc/goal/entry gates.
    class: green
    review: none
    depends_on: []
    carrier: lane t3/roadmap-campaign-updates
    status: working
  - id: E1
    name: Exact 3 cutover on iOS and Web
    scope: Update the Exact pin to Exact 3 and complete the iOS+Web cutover with no legacy Swift migration; verify Exact contract/web/bun tests, CI, and a locked iOS Release archive.
    class: orange
    review: one seat
    depends_on: [E0]
    carrier: none yet
    status: pending
  - id: E2
    name: Continuous persistent GPU Simplex with simplex.bin cross-launch state
    scope: Make GPU Simplex continuous across launches via `simplex.bin` cross-launch state, with versioned fallback and on-device multi-launch trace proof under the native seam rules.
    class: red
    review: two seats
    depends_on: [E0, E1]
    carrier: none yet
    status: pending
  - id: E3
    name: Streamline onboarding and on-device model configuration
    scope: Streamline Autoradio onboarding and on-device model configuration so models configure while the interview talks without blocking manual setup.
    class: orange
    review: one seat
    depends_on: [E0]
    carrier: none yet
    status: pending
  - id: E4
    name: Signed-out / no-Choir-computer local voice turns and retrieval with state carry
    scope: Build local voice turns and retrieval that complete signed out with no Choir computer, and carry local listener state into an attached Choir computer without hidden dossiers.
    class: red
    review: two seats
    depends_on: [E0, E1]
    carrier: none yet
    status: pending
decisions_for_the_owner: []
owner_rulings:
  - on: 2026-12-25
    decision: Exact 3 pivot, Web then iOS cutover, Android Play on Exact 2 first then migrate
    said: 'we get on android store with exact 2 then migrate. ... Exact 3 is a separate rewrite, not a normal bump; Exact 2 is a dead end for Web/iOS, stop polishing it there.'
    read_as: 'Supersedes the 2026-12-19 Android-on-hold ruling: Android is active on Exact 2 (Play path) and migrates to Exact 3 later; Exact 3 cutover proceeds Web first then iOS (Phase 0 Design A/B spike) with no further Exact 2 polish for Web/iOS.'
  - on: 2026-12-19
    decision: roadmap to marketing, Android on hold, and Track 1 Exact 3 / Simplex / local voice
    said: '"Android is on hold until marketing readiness"; refined product sequence to marketing: Design touches — Exact 3 cutover + continuous persistent GPU Simplex (simplex.bin cross-launch state) -> onboarding and on-device model configuration streamlining -> signed-out / no-Choir-computer local voice turns and retrieval.'
    read_as: 'Android is parked until marketing readiness; Track 1 (K13) executes the Exact 3 iOS+Web cutover, continuous persistent GPU Simplex, streamlined onboarding/model configuration, and signed-out local voice turns and retrieval alongside K9 and K14-K16.'
now:
  status: working
  slice: 'Exact 3 Web port scoping then iOS Phase 0 Design A/B spike; Exact Web parity/default cutover; Android Play on Exact 2 in a parallel track, migrating later. Build 1.1 is on the App Store (2026-12-21); v1.2 not archived.'
  source_ref: origin/main b06439201
  deploy_identity: 'staging and Paper VM 32fe2e29a803 (P0 BROKEN during StartTelemetryRetirement; all pushes frozen except lane/texture-retire-streaming)'
  candidate:
    id: none
    state: none
    ref: none
    base: none
    digest: none
    scope: []
  conjecture:
    id: K13-C1
    calibration_claim: none yet (the executing lane precommits its claim before the first behavior station lands)
    claim: 'Cutting iOS and Web to Exact 3 with continuous persistent GPU Simplex (`simplex.bin`), streamlined onboarding, and signed-out local voice turns/retrieval gives a free listener a working no-computer experience while minimizing native-only logic.'
    test: 'Locked iOS Release archive, on-device multi-launch `simplex.bin` trace, signed-out offline voice-turn and retrieval proof, and Exact/repo gates.'
    edge: resource
    delta_o: 'Measure real device cold-launch continuity of `simplex.bin` and signed-out turns on the phone rather than relying on web or unit tests.'
    scope_if_supported: 'Exact 3 Autoradio on iOS and Web with continuous local Simplex state and no-computer signed-out turns and retrieval.'
    status: proposed
    evidence_refs: []
  decision:
    what: 'Execute Exact 3 cutover Web then iOS with a Phase 0 Design A/B spike; Android ships on Exact 2 Play first then migrates (owner 2026-12-25).'
    kind: architecture
    status: settled
    evidence_ref: docs/design/choir-work-plan-2026-12-25.md
    owner_ratification_ref: owner rulings 2026-12-19 and 2026-12-25
  belief:
    believed_state: 'Exact 2 is a dead end for Web/iOS; upstream Exact 3 main (`959050c0a`) is a disjoint rewrite. Exact Web parity/default cutover is in lanes (landing embed, R1 bundle halving, R2 session dedup, many-windows runner-poison fix landed in exact-mobile-train-1); exact-web-ci and /exact/ publish wait behind P0. iOS is the architectural fork: release builds refuse dataActor and named sources are stateless. Android ships on Exact 2 first (pin bump 69f7664971 lane, dark nav chrome, armv7 A13 spike succeeded, combined AAB lane); Play Console/$25 owner-side.'
    main_uncertainty: 'On iOS: whether Design A (stateless app.ts + native providers, ~20-35 agent-days) or Design B (shared TS bundle in local/autoradio via JSC, ~10-18 days) or a hybrid/native core best fits memory/launch, on-device models, Textures and release simplicity. On Android: Play Console setup and signed AAB proof.'
    next_observation: 'Phase 0 iOS spike measurement (memory/launch/release archive) and Web Exact 3 cutover proof; combined arm64+armv7 AAB proof on Motorola and A13.'
  blocker_or_risk: 'Exact Web exact-web-ci/publish wait on P0 recovery; iOS host boundary needs a Phase 0 choice; Android Play Console/$25/signing/service account remains owner-side. Broad scope across cutover, GPU persistence, onboarding and local voice.'
  next_action: 'After P0 recovery land exact-web-ci and publish /exact/ with R1/R2 landings; run Exact 3 Web port and iOS Phase 0 Design A/B spike; land exact2-release pin bump and prove combined AAB on Motorola + A13.'
receipts: []
---

# K13 — Track 1: Exact 3 iOS+Web Cutover, Continuous Persistent Simplex, Onboarding & Signed-Out Local Voice

Standing: governing | kind: wanted | settled-by: owner rulings 2026-12-19 and 2026-12-25

Track 1 of the owner's product sequence, run in parallel beside K9, K24 and
K25. **Updated 2026-12-25:** Exact 2 is a dead end for Web/iOS; cut over Exact 3
Web first then iOS (Phase 0 Design A/B spike). Android is no longer parked: it
ships on Exact 2 first to the Play Store, then migrates to Exact 3 later.
Autoradio 1 v1.1 is on the App Store (2026-12-21).

## Scope and seams

- Exact 3 cutover on iOS and Web; continuous persistent GPU Simplex
  (`simplex.bin` cross-launch state); streamlined onboarding and on-device
  model configuration; signed-out / no-Choir-computer local voice turns and
  retrieval with state carry.
- **Seam 1 (Listener Feedback Event):** emits canonical listened/skipped and
  clip-length feedback consumed by K14 (Autoradio desk learning) and K16
  (engagement), keeping the phone schema decoupled from each consumer.
- **Seam 2 (Story/Segment Image Attachment):** consumes image attachments from
  K16 in Autoradio and Build 12 Dynamic Island by stable attachment ref.
- **Seam 3 (Take & Distribution Draft API):** passes recorded takes to K16's
  unified Takes + distribution desk behind supervised approval.
