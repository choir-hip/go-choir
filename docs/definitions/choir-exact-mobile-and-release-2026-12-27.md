---
definition_version: 7
readiness: executable
authority: Owner direction 2026-12-27 for a clean feasibility decision followed by current-feature releases. Protected changes still require their own reviews.
review: {reviewer: none, frozen_ref: none, verdict: none, evidence_ref: none}
start:
  captured_at: 2026-12-27T08:42:16Z
  source:
    canonical_ref: origin/main 06e317d800ebd2c62f2a7702b8ab63e652bdabcc
    deploy_identity: scripts/check-live-paper-health OK, staging 821f57778607, Paper 5e0ea3e13691, zero alerts
  what_is_true_now:
    - Exact 2 pin 69f7664971 is the shipping baseline. The installed iOS version recorded is 1.1. No Android production receipt is recorded.
    - Exact 3 f120c7b3c7 headless Rust and Web graph probe passed. The staged preview lost themes and controls. No clean device parity proof.
    - 162 worktrees checked before authoring. 126 clean. Treat every unrelated dirty tree as protected regardless of authorship.
  worktrees:
    - {path: ., status: clean, class: goal_candidate, owner: lead, touch: read_only, recovery: leave in place}
    - {path: "/Users/wiz/.t3/worktrees/go-choir/t3-2c4a33ed-f5bd9d5835ebc5f7", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/.t3/worktrees/go-choir/t3-44ea9e49-caa06448d4b2349c", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/.t3/worktrees/go-choir/t3-6c2119fd-b3889e5542eb72c4", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/.t3/worktrees/go-choir/t3-97d433cf-71051db1d39f3181", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.claude/worktrees/agent-a1b17d86534254466", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.claude/worktrees/agent-a24101c88f35f9b4e", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.claude/worktrees/agent-a2a80fb2d08e619a6", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.claude/worktrees/agent-a4985934c4f3ba589", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.claude/worktrees/agent-a5e1ae4f10af11e01", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.claude/worktrees/agent-aeb30cf812fbca4b3", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.lane/trees/acct-old", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.lane/trees/autoradio-design", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.lane/trees/dl-consent", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.lane/trees/exr-stack", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.lane/trees/lane/tiny-voca-assets", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.lane/trees/lane/tiny-voca-native", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.lane/trees/p1-st2-forecast-fields", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.lane/trees/paper-publish-probe", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.lane/trees/rev-cap5", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.lane/trees/rev-corpus", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.lane/trees/rev-decrec", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.lane/trees/rev-logs6", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.lane/trees/rev-mlist2", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.lane/trees/rev-onboard8", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.lane/trees/rev-open2", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.lane/trees/rev-pk8", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.lane/trees/rev-pro", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.lane/trees/rev-purge", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.lane/trees/rev-purge2", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.lane/trees/rev-resta", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.lane/trees/rev-s3", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.lane/trees/rev-spacer", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.lane/trees/rev-store5", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.lane/trees/rev-texnew2", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.lane/trees/rev-voicemore", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.lane/trees/unified-voice-download", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
finish:
  deliver: Choose the client by evidence, then deliver polished Autoradio iOS 1.2 and Android on Google Play with today's feature set intact.
  artifact: Decision record and reproducible device matrix linked from this file, signed release builds, public store listings and verified installed versions.
  acceptance:
    - action: Run M1 controls and record a stock result per OS, any smallest binding and the exact blocker or success. Apply the decision rule below.
      proves: A reproducible platform decision or a documented conservative fallback.
      evidence_class: device traces and frozen source review
    - action: For adoption require M2 and M3 on both phones and Web. For fallback document the failed or unresolved gates and rerun the release matrix on Exact 2.
      proves: The selected client preserves current workflows. Future capability claims extend only to observed experiments.
      evidence_class: matched device recordings, regression fixtures and owner inspection
    - action: Install signed builds via TestFlight and Play testing, upgrade from the prior supported install where available, then repeat release smoke from both public stores and verify staging API identity and Paper health.
      proves: Existing users can upgrade and new users can install and use both public releases.
      evidence_class: store receipts, installed versions, deployed proof and device logs
  rollback: Keep Exact 2 build inputs and prior service versions. Revert isolated changes before release. Halt phased rollout on regression and issue a corrected higher build for installed users.
  landing:
    required: true
    environment: production
    required_receipts: [pushed_commit, ci, deploy, environment_identity, deployed_acceptance, store_receipts]
value:
  better_means: Reduce release risk and the cost of changing live software while preserving the experience people already use.
  goodharting_would_be: Calling a custom demo, a green compilation, reduced themes or a store upload a shipped equivalent app.
homotopy:
  realism_axis: Same article and revision bytes from headless evaluator through native controls, ordinary release builds, real workflows and store installs.
boundaries:
  mutation_class: red
  authority_sources: [owner direction 2026-12-27, docs/choir-doctrine.md, AGENTS.md, docs/big-picture.md]
  must_preserve: [one owner per Texture, portable APIs and revisions, shared logic, device privacy, no silent UI degradation, P0 interrupt]
  excluded: [compatibility adapter, preview cutover, team ownership, new shipping features, arbitrary downloaded code, production fork protocol, unapproved spending]
  protected_surfaces: [auth and sessions, publication and tape, owner data, signing, deployment routing, public distribution]
  heresy_delta: None. No renderer gains write authority. Reopen the conjecture before changing that boundary.
stations:
  - {id: M0, name: Freeze parity baseline, scope: Record current Exact 2 journeys and known defects on matched devices, class: yellow, review: none, depends_on: [], carrier: none, status: pending}
  - {id: M1, name: Mobile connection, scope: Minimal clean Exact 3 app and upstream controls on iOS and Android, class: orange, review: one seat, depends_on: [], carrier: none, status: pending}
  - {id: M2, name: Future capability tests, scope: Article and inbox experiments on disposable fixtures only, class: orange, review: one seat, depends_on: [M1], carrier: none, status: pending}
  - {id: M3, name: Parity and decision, scope: Compare the clean client or document fallback against the M0 baseline, class: red, review: two seats, depends_on: [M0, M2], carrier: none, status: pending}
  - {id: M4, name: Release polish, scope: Fix current workflows and verify signed upgrade builds on the chosen client, class: red, review: two seats, depends_on: [M3], carrier: none, status: pending}
  - {id: M5, name: iOS 1.2, scope: TestFlight through App Store acceptance and live smoke, class: red, review: two seats, depends_on: [M4], carrier: none, status: pending}
  - {id: M6, name: Android Play, scope: Play test track through public listing and live smoke, class: red, review: two seats, depends_on: [M4], carrier: none, status: pending}
decisions_for_the_owner:
  - id: D1
    question: What if a capability requires owning a substantial engine fork?
    why: Permanent platform maintenance changes release cost.
    options: [retain Exact 2, separately authorize fork]
    default: Keep Exact 2 for this release.
owner_rulings:
  - on: 2026-12-27
    decision: Sequence
    said: 'I want to prove or disprove that exact 3 works, then polish and ship our current feature set as iOS v1.2 and android on play store. Then add more capabilities.'
  - on: 2026-12-27
    decision: Branches
    said: 'This keeps all textures having a single owner.'
now:
  status: working
  slice: 'M1 mobile proof and M0 baseline capture'
  source_ref: origin/main 06e317d800ebd2c62f2a7702b8ab63e652bdabcc
  deploy_identity: staging 821f57778607, Paper 5e0ea3e13691
  candidate: {id: none, state: none, ref: none, base: none, digest: none, scope: []}
  conjecture:
    id: K26-C1
    calibration_claim: 20261227T0843Z-exact3-stock-mobile-widget
    claim: Stock Exact 3 release hosts on both phones can run a remotely supplied interactive article widget without custom native mounting code.
    test: Compare ordinary builds and hand-written upstream controls on the same devices using the same X3WD frames, offline slider and online revision swap.
    edge: missing_oracle
    delta_o: Record frame hashes, mounted pixels, gesture results and network traces by device and build, including the failing control path.
    scope_if_supported: Only the tested widget, devices and pin. Full shell parity requires separate evidence.
    status: active
    evidence_refs: [docs/evidence/exact3-port-texture.md]
  decision:
    what: Evaluate clean Exact 3 first. Preserve Exact 2 as release fallback. Ship existing features before additions.
    kind: operational
    status: settled
    evidence_ref: docs/big-picture.md#programmable-textures-and-the-client
    owner_ratification_ref: owner direction 2026-12-27
  belief:
    believed_state: Headless computation works. Physical mobile mounting in an ordinary app is unproved.
    main_uncertainty: Does each installed host connect to the widget without replicating app logic in native code?
    next_observation: Same-frame control and clean release app on an iPhone, then Android under the Mac lock.
  blocker_or_risk: Device access, signing and Play account readiness are unverified. A placeholder or simulator alone cannot decide feasibility.
  next_action: Reconcile main, run scripts/check-live-paper-health, inventory devices and signing without printing identifiers, then freeze the port fixture and Exact 2 reference build.
receipts: []
---

# K26 — Clean Exact 3 decision and mobile releases

Use the [fixture and acceptance matrix](../evidence/exact3-port-texture.md#release-decision).
Keep the shared domain code, assets and APIs. Build fresh Exact 3 views directly.
No rewriting Exact 2 source, stripping gestures or substituting palettes.

## Decision rule

Start M0 and M1 independently. Serialize Mac builds under the lead lock.
Test both stock hosts before attributing failure to the engine. A demo passing
where stock fails warrants one isolated public bridge experiment. A small
reusable mount is acceptable if shared logic stays shared. Distinguish a
missing device from a negative result. On a confirmed blocker mark dependent
Exact 3 experiments superseded with evidence and take the M3 fallback path.
At the stock claim deadline decide on available evidence. If inconclusive,
keep Exact 2 for shipping and name the unproved claim. No open-ended port.

M2 covers author edits without rebuilding, single-owner forks and explicit
upstream approval, a rejected update, playback-driven visuals, manual focus,
and inbox edits with a surviving draft. Test account changes, cancellation,
lock-screen playback and offline recovery. M3 requires the full linked matrix,
including every theme, accessibility and owner review on matched hardware.
Any unresolved regression blocks adoption. A later regression reopens M3.

## Delivery discipline

Record a forecast before each decisive test. Preserve failures and artifact
hashes. Split red surfaces into separately reviewed, deployed changes with
their own rollback and receipts. Follow AGENTS.md for lanes, scripts/land,
Mac locks, native exceptions and live Paper checks. Only disposable d@e
fixtures for adversarial tests. Recheck store requirements before submission.
Owner-only credentials, agreements, spending and irreversible actions await
the owner. Record a blocked store independently and continue the other.
