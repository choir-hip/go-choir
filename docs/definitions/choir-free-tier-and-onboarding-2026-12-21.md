---
definition_version: 7
readiness: executable
authority: 'owner rulings of 2026-12-21 ("make our free tier its own mission. Well, combine it with onboarding since both heavily involve selecting the right on-device models"; 10-day finish-strong plan with Autoradio 1.4 = Free Tier & Onboarding) and docs/big-picture.md ("What is offered" free worldwide tier + Level 3 onboarding).'
review:
  reviewer: none (owner rulings of 2026-12-21 authorize this mission; each station carries its own orange or red review tier)
  frozen_ref: none
  verdict: none
  evidence_ref: docs/big-picture.md
start:
  captured_at: 2026-12-21T17:38Z
  source:
    canonical_ref: origin/main 9a96d046a
    deploy_identity: 'Autoradio 1 v1.1 (Build 510786, commit 203b4113c) submitted to App Review (WAITING_FOR_REVIEW) with 40 Rothko/Gzhel screenshots and 29.5s App Preview; staging serving 9a96d046a.'
  what_is_true_now:
    - 'Today, every free sign-up still spawns a 4 GiB Firecracker VM on Node B (docs/big-picture.md: "every free account gets its own VM, because there are no users yet"). This must change before public marketing launch or a traffic spike will exhaust Node B RAM/disk.'
    - 'Signed-out listeners can play the public front page, but a voice turn still requires an account key (`TurnGate.swift`) and hits the server (`POST /api/autoradio/turns`); there is no complete signed-out on-phone turn + local paper retrieval loop.'
    - 'On-device model configuration is manual and separate from first-run onboarding; device RAM/storage-aware selection of Silero, Fluid Speech Pro/Mini, Tiny Voca, and `<2B` local LLM is not yet unified into onboarding.'
    - 'Programmatic Exact Texture onboarding (an interactive interest & intensity survey using the Gzhel horizontal-swipe primitive from K18) is not yet built.'
  worktrees:
    - path: /Users/wiz/Dev/go-choir
      status: clean
      class: user_wip
      owner: primary checkout
      touch: forbidden
      recovery: never edit in the primary checkout; always work in lanes
    - path: /Users/wiz/Dev/go-choir/.lane/trees/plan-dec21-10day-free-tier-onboarding
      status: clean
      class: goal_candidate
      owner: planning docs lane
      touch: goal_owned
      recovery: lane rm after landing
finish:
  deliver: 'Autoradio 1.4 ships a self-sufficient Free Tier & Onboarding experience: free sign-ups and signed-out listeners provision zero cloud Firecracker VMs on Node B; first-run onboarding detects device RAM/storage to select and configure the right on-device voice and local `<2B` models while running an interactive Exact Texture interest/intensity survey; signed-out local voice turns and paper retrieval work end to end; and upgrading to a paid or invited Choir computer carries listener state cleanly as readable text.'
  artifact: 'Host admission split (`internal/auth`, `internal/vmctl`, `internal/proxy`) gating cloud VM provisioning to paid/invited entitlements; Pure Exact onboarding Texture & model-selection coordinator in `mobile/AutoradioLab/`; signed-out local voice turn & retrieval path; state-carry handoff into a new Choir computer; staging + slim-simulator proofs.'
  acceptance:
    - action: register a new free-tier drill account on staging and inspect Node B vmctl computer inventory
      proves: free-tier sign-up creates zero Firecracker VMs on Node B while paid/invited entitlement still provisions a computer cleanly
      evidence_class: staging deployed proof + Go tests
    - action: run a cold signed-out onboarding tour on a slimmed iOS simulator (`AR_SIM_NAME`, lead build under the lock) across low-RAM and 8 GB+ device profiles
      proves: onboarding selects the right on-device model tier for the device, completes the Exact Texture Gzhel-swipe interest/intensity survey, and answers a signed-out local voice turn over public front-page stories with no account key
      evidence_class: CI + Bun/Exact suites + slim-simulator proof + `scripts/check-autoradio-native-boundary`
    - action: sign an onboarded signed-out listener into a drill Choir computer on staging and read the listener profile/queue state on the computer
      proves: onboarding preferences, queue, and heard history carry into the Choir computer as readable editable text without losing state
      evidence_class: staging deployed proof + Go/Exact tests
  rollback: 'Each station reverts by `git revert` of its landing commit; host admission split reverts cleanly without deleting existing computers.'
  landing:
    required: true
    environment: staging
    required_receipts: [pushed_commit, ci, deploy, environment_identity, deployed_acceptance]
value:
  better_means: 'Anyone in the world can install Autoradio 1, get the right on-device voice and local intelligence configured automatically during a tactile Exact Texture onboarding, and listen + converse for free at near-zero server cost per user — reserving cloud Firecracker VMs for paid and invited Choir computers.'
  goodharting_would_be: 'Leaving free sign-ups spawning Node B VMs behind a flag; shipping a static form instead of an Exact Texture onboarding survey; claiming signed-out voice works while silently requiring a minted key; or adding new native Swift/Kotlin outside the voice/device-facts boundary.'
homotopy:
  realism_axis: 'host free-tier no-VM admission (O1) -> device-aware on-device model selection (O2) -> signed-out local voice turn & retrieval (O3) -> programmatic Exact Texture onboarding survey & state carry (O4)'
boundaries:
  mutation_class: 'red for O1 (auth/session/vmctl admission) and O3 (voice turn gate); orange for O2 and O4 (Exact UI and onboarding state carry); this goal-file commit is green'
  authority_sources:
    - 'owner ruling 2026-12-21: "make our free tier its own mission. Well, combine it with onboarding since both heavily involve selecting the right on-device models"; "Onboarding not orientation"'
    - 'docs/big-picture.md: free worldwide offer (compute on the phone), paid cloud computer (VM), Level 3 programmatic Texture onboarding'
    - 'AGENTS.md: phone app is Exact, only voice is native; no switches; red changes get two seats'
  must_preserve:
    - 'Existing paid/owner/drill Choir computers continue booting and routing without regression'
    - 'No new `.swift`/`.kt` outside voice or minimal device-memory/disk facts (`scripts/check-autoradio-native-boundary` ceiling respected)'
    - 'Account deletion (`internal/accountpurge`) works for both no-VM free accounts and cloud-computer accounts'
    - 'No arbitrary limits on our own model calls; no secrets or owner emails in repo or output'
  excluded:
    - 'Android parity work (parked until marketing readiness)'
    - 'StoreKit 2 IAP billing UI (sequenced alongside paid launch once pricing is finalized, unless owner pulls forward)'
    - 'Visual Radio desk DSL (Autoradio 1.5)'
  protected_surfaces:
    - 'Auth, session, account admission & vmctl provisioning (`internal/auth/`, `internal/vmctl/`, `internal/proxy/`)'
    - 'Autoradio native boundary (`mobile/AutoradioKit/`, `mobile/exact-package/apple/`, `scripts/check-autoradio-native-boundary`)'
stations:
  - id: O0
    name: Register K21 Free Tier & Onboarding goal and claim
    scope: This goal file, claim 20261221T1738Z-k21-free-tier-onboarding-no-cloud-vm, and campaign registration.
    class: green
    review: none
    depends_on: []
    carrier: landed on origin/main
    status: landed
  - id: O1
    name: Free-tier no-cloud-VM host admission split
    scope: Separate free accounts (no Firecracker VM provisioned on Node B) from paid/invited Choir computer entitlements in auth/vmctl/proxy; verify account deletion handles no-VM accounts cleanly.
    class: red
    review: two-seat
    depends_on: [O0]
    carrier: 'landed on origin/main c0d4f149a (Seat 1 DeepSeek CLEAR + Seat 2 Sonnet CLEAR, Lane CI 50878047111 green, Main CI 50884347065 + Deploy 157068360641 green; live unauth 401 verified on /auth/whoami and /api/compute/status; staging free-signup drill still owed)'
    status: landed
  - id: O2
    name: Device-aware on-device model selection and download flow
    scope: Read device RAM/storage tier, select optimal voice & `<2B` local LLM profile (Silero, Fluid Speech Pro/Mini, Tiny Voca, local LLM), and manage resumable download/readiness cleanly in Exact.
    class: orange
    review: one-seat
    depends_on: [O0]
    carrier: 'landed on origin/main 889b502c5 (Seat 2 Sonnet rev2 CLEAR, Lane CI 50889694832 green, Main CI 50894715413 + Deploy 157106452727 green; pure shared Exact, zero .swift/.kt)'
    status: landed
  - id: O3
    name: Signed-out local voice turns and paper retrieval
    scope: Complete voice turns and public-paper retrieval locally on the phone with zero account key and zero cloud VM, falling back gracefully on lower-RAM devices.
    class: red
    review: two-seat
    depends_on: [O2]
    carrier: 'landed on origin/main 17860f959 (Seat 1 DeepSeek rev2 CLEAR + CONFIRMED none + Coordinator RED audit, Lane CI 50924832460 green, check-app-compiles ok iPhone 137s, 162 SwiftPM tests + 2,982 Bun tests pass, native boundary unchanged at 30/2,760/12)'
    status: landed
  - id: O4
    name: Programmatic Exact Texture onboarding survey and state carry
    scope: Interactive Exact Texture interest & intensity survey (Gzhel horizontal swipe) paired with model setup; carry signed-out listener preferences, queue, and heard history into a Choir computer on sign-in as readable text.
    class: orange
    review: one-seat
    depends_on: [O1, O2, O3]
    carrier: 'landed on origin/main f9cc43e6c (Seat 1 DeepSeek rev2 CLEAR, Lane CI 50910100408 green, Main CI 50916089307 + Deploy 157176124694 green; 2,982 Bun tests + 3/3 Exact web tests pass, pure shared Exact)'
    status: landed
decisions_for_the_owner:
  - id: D1
    question: For 1.3/1.4 launch readiness, should StoreKit 2 IAP be added inside 1.4 or held for January while cloud computers remain invite-gated during December?
    why: Determines whether O1 checks an invite allowlist first or integrates StoreKit 2 receipts immediately.
    options: 'invite-gated cloud VMs in 1.4 + StoreKit 2 IAP in January; add StoreKit 2 IAP directly in 1.4'
    default: 'invite-gated cloud VMs in 1.4 (fast, unblocks public free-tier launch immediately) with StoreKit 2 IAP in January'
owner_rulings:
  - on: 2026-12-21
    decision: Free Tier & Onboarding combined as dedicated mission K21 (Autoradio 1.4)
    said: '"Ahh, we should make our free tier its own mission. Well, combine it with orientation since both heavily involve selecting the right on-device models." and "Orientation/onboarding. I mean onboarding nor orientation"'
    read_as: 'Create dedicated station K21 ("Free Tier & Onboarding") targeting Autoradio 1.4, unifying no-cloud-VM free-tier admission, device-aware on-device model selection, signed-out local voice turns, and programmatic Exact Texture onboarding + state carry.'
now:
  status: working
  slice: 'All four implementation stations O1-O4 are LANDED on origin/main (`c0d4f149a` O1, `889b502c5` O2, `17860f959` O3, `f9cc43e6c` O4), host slices deployed to Node B + Node A, and real iPhone app compilation verified at `17860f959` (137s, 2,982 Bun tests, 30/2,760/12 native ceiling unchanged). Remaining acceptance proofs before closing K21: staging free-tier registration drill (0 VMs), slim-simulator cold onboarding tour across RAM profiles, and staging signed-out -> signed-in state-carry drill.'
  source_ref: origin/main 17860f959
  deploy_identity: 'staging serving e06f19758 (includes O1 `c0d4f149a`, O2 `889b502c5`, O4 `f9cc43e6c`); mobile-only O3 at `17860f959` (iPhone compiled ok 137s, CI 50924832460 green).'
  candidate:
    id: none
    state: none
    ref: none
    base: none
    digest: none
    scope: []
  conjecture:
    id: K21-C1
    calibration_claim: 20261221T1738Z-k21-free-tier-onboarding-no-cloud-vm
    claim: 'Unifying Free Tier admission (zero cloud VM for free users) with device-aware model selection and an interactive Exact Texture onboarding survey lets any user install Autoradio 1 and complete local voice turns at near-zero server cost per free listener.'
    test: 'Staging free-tier sign-up spawns 0 Node B VMs and slim-simulator cold onboarding selects the right on-device models and completes a signed-out local voice turn.'
    edge: resource
    delta_o: 'Measure actual cold-start RAM peak and model download completion on both 6 GB and 8 GB+ device profiles.'
    scope_if_supported: 'Free worldwide Autoradio 1 tier and first-run onboarding on iOS (and later Android).'
    status: proposed
    evidence_refs: []
  decision:
    what: 'Sequence K21 stations O1 -> O2 -> O3 -> O4 targeting Autoradio 1.4 (Dec 29), using invite-gated cloud VMs by default (D1) until StoreKit 2 IAP lands.'
    kind: architecture
    status: settled
    evidence_ref: docs/big-picture.md
    owner_ratification_ref: 'owner rulings of 2026-12-21 combining Free Tier & Onboarding into a dedicated mission'
  belief:
    believed_state: 'All four K21 stations (O1-O4) are implemented, cross-provider reviewed, landed on `origin/main` (`17860f959`), and compiled for iPhone (137s). O1 host admission split is live on Node B + Node A.'
    main_uncertainty: 'Real-device memory headroom when running Silero + Fluid Speech + Tiny Voca + `<2B` local LLM simultaneously during first-run onboarding on 6 GB iPhones, and end-to-end signed-out retrieval + state-carry against a live staging drill computer.'
    next_observation: 'Run the staging free-tier zero-VM drill, slim-simulator cold onboarding tour across RAM profiles, and d@e state-carry acceptance check to settle claim 20261221T1738Z-k21-free-tier-onboarding-no-cloud-vm.'
  blocker_or_risk: 'Device/simulator acceptance proofs and staging drill proofs are still owed before closing K21.'
  next_action: 'Run the three K21 acceptance proofs (staging free-tier zero-VM registration, slim-simulator cold onboarding + signed-out local voice turn, and d@e state-carry verification) under the Mac build lock.'
receipts: []
---

# K21 — Free Tier & Onboarding (Autoradio 1.4)

Standing: governing | kind: wanted | settled-by: owner ruling 2026-12-21 combining Free Tier and Onboarding into a dedicated mission

Runs with `/goal docs/definitions/choir-free-tier-and-onboarding-2026-12-21.md`.

## Why Free Tier and Onboarding Are One Mission

Both hinge on the exact same core engineering problem: **selecting, downloading, and orchestrating the right on-device voice and local LLM models for the listener's hardware** so Autoradio 1 delivers an immediate, magical, signed-out experience without provisioning a 4 GiB cloud Firecracker VM on Node B for every free install.

## Relationship to Other Stations

- **K13** (Exact 3 & persistent GPU Simplex): K21 assumes the Exact shared runtime and takes over the onboarding, on-device model configuration, and signed-out local voice deliverables from K13 so K13 can focus cleanly on Exact 3 + persistent GPU Simplex (`simplex.bin`).
- **K14** (Autoradio desk learning): When a free listener later upgrades to a paid or invited Choir computer, O4 hands their local preferences, queue, and heard state into K14's Autoradio desk as readable, editable text.
- **K18** (Gzhel surfaces & Chatbox): O4 reuses K18's Gzhel horizontal-swipe primitive for the tactile Exact Texture interest/intensity onboarding survey.
