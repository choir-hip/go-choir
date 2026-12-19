---
definition_version: 7
readiness: executable
authority: 'owner roadmap ruling 2026-12-19: "Android is on hold until marketing readiness"; product sequence to marketing starts with Exact 3 cutover + continuous persistent GPU Simplex (simplex.bin cross-launch state), onboarding and on-device model configuration streamlining, then signed-out / no-Choir-computer local voice turns and retrieval.'
review:
  reviewer: none (owner roadmap ruling 2026-12-19 is the authority; station authored as docs-only registration)
  frozen_ref: none
  verdict: none
  evidence_ref: docs/definitions/choir-campaign-2026-11-27.md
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
  deliver: 'Autoradio runs Exact 3 on iOS and Web with continuous persistent GPU Simplex state (`simplex.bin`) across launches, streamlined onboarding and on-device model configuration, and signed-out local voice turns plus retrieval with no Choir computer.'
  artifact: 'Exact 3 iOS+Web cutover commits, persistent GPU Simplex `simplex.bin` cross-launch implementation and tests, streamlined onboarding/model-configuration flow, signed-out local turn/retrieval path with optional state carry into a Choir computer, locked iOS TestFlight build, and staging/device receipts.'
  acceptance:
    - action: cut iOS and Web to Exact 3 at the pinned Exact revision, pass contract/web/bun tests and CI, and build a locked iOS Release archive
      proves: Autoradio runs the Exact 3 cutover on both active clients while Android remains parked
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
    - 'docs/big-picture.md and docs/definitions/choir-campaign-2026-11-27.md'
  must_preserve:
    - 'Everything shared code can carry stays in Exact; native code only for voice and platform-exclusive GPU/audio seams with a reason beside each file'
    - 'A page moved to Exact starts fresh; no legacy Swift state migration'
    - 'No cloud voice models; signed-out turns and retrieval run locally with no Choir computer'
    - 'Android stays parked until marketing readiness'
    - 'One Mac native build at a time through ~/.cache/autoradio-mac-build.lock; worker lanes never run native builds or setup-exact.sh/build-lab.sh'
    - 'Never submit to App Store Review automatically'
  excluded:
    - 'Android parity or new Android work (on hold until marketing readiness)'
    - 'Cloud voice models or requiring a Choir computer for a free listener turn'
    - 'Takes/social distribution (K16), Autoradio desk learning (K14), and sparse beats/media services (K15/K16)'
  protected_surfaces:
    - 'Autoradio native boundary (scripts/check-autoradio-native-boundary, mobile/exact-package/, mobile/AutoradioKit/)'
    - 'Exact pin, shared build tree, and Mac build lock'
    - 'Signed-out turn/retrieval path and local state store'
stations:
  - id: E0
    name: Author and land K13 goal file, campaign entry, and big-picture amendment
    scope: Register K13 in docs/definitions/choir-campaign-2026-11-27.md and record the 2026-12-19 roadmap and Android-on-hold ruling in docs/big-picture.md; pass doc/goal/entry gates.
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
  - on: 2026-12-19
    decision: roadmap to marketing, Android on hold, and Track 1 Exact 3 / Simplex / local voice
    said: '"Android is on hold until marketing readiness"; refined product sequence to marketing: Design touches — Exact 3 cutover + continuous persistent GPU Simplex (simplex.bin cross-launch state) -> onboarding and on-device model configuration streamlining -> signed-out / no-Choir-computer local voice turns and retrieval.'
    read_as: 'Android is parked until marketing readiness; Track 1 (K13) executes the Exact 3 iOS+Web cutover, continuous persistent GPU Simplex, streamlined onboarding/model configuration, and signed-out local voice turns and retrieval alongside K9 and K14-K16.'
now:
  status: working
  slice: 'K13 Track 1 docs registration complete; E1-E4 pending. Android parked; Build 12 (`1.1 (507362)`, origin/main `b9c5da329`) is the TestFlight baseline.'
  source_ref: origin/main b9c5da329
  deploy_identity: 'unknown in this docs-only lane; last recorded staging node-b and node-a on e787bd4d7'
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
    what: 'Execute K13 Track 1 after the 2026-12-19 owner roadmap ruling; Android parked.'
    kind: architecture
    status: settled
    evidence_ref: docs/definitions/choir-campaign-2026-11-27.md
    owner_ratification_ref: owner roadmap ruling 2026-12-19
  belief:
    believed_state: 'Build 12 (`1.1 (507362)`, origin/main `b9c5da329`) is the TestFlight baseline; Exact 3 cutover, persistent `simplex.bin` Simplex, streamlined onboarding, and signed-out local voice turns/retrieval are not yet built; Android is on hold.'
    main_uncertainty: 'Whether continuous persistent GPU Simplex keeps state across cold launches and foreground/background transitions without stalls, and whether signed-out local turns and retrieval meet acceptable latency offline on device.'
    next_observation: 'Pin Exact 3 and run a multi-launch device trace of `simplex.bin`; measure signed-out turn and retrieval latency with no Choir computer.'
  blocker_or_risk: 'Broad scope across Exact cutover, GPU persistence, onboarding, and local voice. Implementation requires review seats and locked Mac device builds. Android is intentionally parked; no blocking owner decision recorded.'
  next_action: 'Begin E1 Exact 3 cutover on iOS+Web and E2 `simplex.bin` cross-launch trace proof; keep Android parked.'
receipts: []
---

# K13 — Track 1: Exact 3 iOS+Web Cutover, Continuous Persistent Simplex, Onboarding & Signed-Out Local Voice

Standing: governing | kind: wanted | settled-by: owner roadmap ruling 2026-12-19

Track 1 of the owner's 2026-12-19 product sequence to marketing, run in
parallel beside K9 and K14-K16. Android is on hold until marketing readiness;
Build 12 (`b9c5da329`, `1.1 (507362)`) is the TestFlight baseline.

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
