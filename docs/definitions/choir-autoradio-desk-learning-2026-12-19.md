---
definition_version: 7
readiness: executable
authority: 'owner roadmap ruling 2026-12-19: product sequence item 4 — Autoradio desk in the Choir computer plus K9 listener learning (clip length, listen vs. skip) and signed-out to Choir computer state carry.'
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
    - 'The `autoradio` desk is a 2-route manifest, not yet a full four-stroke desk in the Choir computer.'
    - 'K9 (WM0-WM8) provides the shared hypergraph and four-stroke engine; Autoradio listener learning is not wired to it as this track.'
    - 'K9 listener learning for content-driven clip length and listen-vs-skip taste is not built in this track.'
    - 'Listener state currently lives on the signed-out phone; state carry from a signed-out listener into a Choir computer is not built.'
    - 'Build 12 (`1.1 (507362)`, origin/main `b9c5da329`) is the TestFlight baseline.'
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
  deliver: 'The Autoradio desk is promoted from a 2-route manifest to a four-stroke desk in the Choir computer, learns content-driven clip length and listen-versus-skip taste through K9, and carries a signed-out listener''s state into a Choir computer.'
  artifact: 'Four-stroke Autoradio desk registration and strokes in the Choir computer, K9-backed clip-length and listen/skip forecast + settlement records, readable/editable listener state carried into an attached computer, CI/deploy receipts, and device/staging proofs.'
  acceptance:
    - action: verify the `autoradio` desk registered as a four-stroke desk (forecast, outcome, lesson, trust) in the Choir computer and passes desk protocol/custody tests
      proves: the Autoradio desk is promoted from a 2-route manifest to a four-stroke desk
      evidence_class: CI + desk protocol tests + staging proof
    - action: run live/staging forecasts for content-driven clip length and listen-vs-skip, settle them on listener outcomes, and verify lessons change subsequent clip selection
      proves: K9 listener learning improves clip length and listen/skip taste from real outcomes
      evidence_class: deployed proof on staging + replayable forecast/outcome count
    - action: start signed out, listen and build local state, then attach a Choir computer and verify readable, editable personalization text carries without a hidden dossier
      proves: signed-out to Choir computer state carry preserves listener state under the privacy boundary
      evidence_class: staged end-to-end proof + Exact tests
  rollback: 'Docs registration reverts by reverting this commit. Each implementation station lands independently with review and CI and reverts cleanly by git revert; appended hypergraph forecasts/outcomes stay readable after revert, and carried personal text is user-owned and deletable.'
  landing:
    required: true
    environment: staging
    required_receipts: [pushed_commit, ci, deploy, environment_identity, deployed_acceptance]
value:
  better_means: 'Autoradio learns what a listener hears and skips and the right clip length for each piece of content, as a first-class four-stroke desk in the Choir computer, while a signed-out listener can later carry state into a computer without losing history.'
  goodharting_would_be: 'Keeping a 2-route manifest and calling it a desk; scoring listen/skip on unobservable proxies; promoting clip lengths by hardcoded priors without settled outcomes; writing hidden dossiers on listeners; or claiming state carry from a local test.'
homotopy:
  realism_axis: '2-route autoradio manifest -> four-stroke desk in the Choir computer -> K9 content-driven clip-length and listen-vs-skip learning loop -> signed-out to Choir computer state carry.'
boundaries:
  mutation_class: 'red (desk custody/leases, K9 forecast/outcome writes, and personal state carry; this docs station is green)'
  authority_sources:
    - 'Owner roadmap ruling 2026-12-19: product sequence item 4, Autoradio desk in Choir computer + K9 listener learning (clip length, listen vs. skip)'
    - 'AGENTS.md (desks are package desks; four-stroke precommitment records; no hidden dossiers; personalization is readable, editable text on the person''s computer)'
    - 'docs/learning-engine.md and docs/design/world-machine-spec-2026-12-10.md'
  must_preserve:
    - 'All listener personalization stays on the person''s computer as readable, intelligible, editable text; no hidden dossiers'
    - 'Forecast, outcome, lesson, trust strokes use the K9 hypergraph primitive; no separate mock learner or parallel table'
    - 'Custodian desk read/write ownership and desk-to-desk precommitment records hold'
    - 'Signed-out listener data remains local until explicit transfer/attachment; no silent upload to the shared graph'
    - 'One Mac native build at a time through the lock; no native builds in worker lanes'
  excluded:
    - 'Android parity (on hold until marketing readiness)'
    - 'Exact 3 cutover, Simplex, onboarding, and local voice turns (K13)'
    - 'Multi-platform distribution and image corpus (K16)'
  protected_surfaces:
    - 'Choir desk registry, custody/leases, and desk protocol'
    - 'K9 hypergraph event store and append/replay boundaries'
    - 'Personal computer privacy boundary and signed-out local state'
stations:
  - id: R0
    name: Author and land K14 goal file, campaign entry, and big-picture amendment
    scope: Register K14 in docs/definitions/choir-campaign-2026-11-27.md and record the 2026-12-19 roadmap ruling in docs/big-picture.md; pass doc/goal/entry gates.
    class: green
    review: none
    depends_on: []
    carrier: lane t3/roadmap-campaign-updates
    status: working
  - id: R1
    name: Promote autoradio from a 2-route manifest to a four-stroke desk
    scope: Register `autoradio` as a full four-stroke desk in the Choir computer with forecast/outcome/lesson/trust strokes on the K9 hypergraph primitive and proper desk protocol/custody tests.
    class: red
    review: two seats
    depends_on: [R0]
    carrier: none yet
    status: pending
  - id: R2
    name: K9 listener learning for clip length and listen-vs-skip taste
    scope: Learn content-driven clip length and listen-versus-skip taste from actual listener outcomes through K9 forecasts, settlements, and lessons, surfacing read-only summaries to the Autoradio desk.
    class: orange
    review: one seat
    depends_on: [R1]
    carrier: none yet
    status: pending
  - id: R3
    name: Signed-out to Choir computer listener state carry
    scope: 'Carry a signed-out listener''s local state (queue, heard history, learned preferences) into a newly attached Choir computer as readable, editable personal text without hidden dossiers.'
    class: red
    review: two seats
    depends_on: [R1]
    carrier: none yet
    status: pending
decisions_for_the_owner: []
owner_rulings:
  - on: 2026-12-19
    decision: roadmap to marketing and Track 2 Autoradio desk promotion + K9 listener learning
    said: 'product sequence to marketing item 4: Autoradio desk in the Choir computer plus K9 listener learning (clip length, listen vs. skip); signed-out to Choir computer state carry.'
    read_as: 'Track 2 (K14) runs alongside K9 and K13/K15/K16: promote `autoradio` from a 2-route manifest to a four-stroke desk, learn content-driven clip length and listen/skip taste through K9, and carry signed-out state into a Choir computer.'
now:
  status: working
  slice: 'K14 Track 2 docs registration complete; R1-R3 pending.'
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
    id: K14-C1
    calibration_claim: none yet (the executing lane precommits its claim before the first behavior station lands)
    claim: 'Promoting `autoradio` to a four-stroke desk and learning content-driven clip length plus listen-vs-skip taste through K9 improves listener retention over static clip rules, and signed-out personal state carries cleanly into an attached Choir computer.'
    test: 'Desk protocol/custody tests, live/staging settled forecast counts and clip-selection changes, and a signed-out attach-and-carry end-to-end proof.'
    edge: independence
    delta_o: 'Score forecasts on real listener ended/skip outcomes and require a visible change in subsequent clip selection, not just recorded forecasts.'
    scope_if_supported: 'Four-stroke Autoradio desk learning clip length and listen/skip taste with privacy-preserving signed-out state carry.'
    status: proposed
    evidence_refs: []
  decision:
    what: 'Execute K14 Track 2 after the 2026-12-19 owner roadmap ruling.'
    kind: architecture
    status: settled
    evidence_ref: docs/definitions/choir-campaign-2026-11-27.md
    owner_ratification_ref: owner roadmap ruling 2026-12-19
  belief:
    believed_state: '`autoradio` is a 2-route manifest; K9 provides the hypergraph/four-stroke engine but Autoradio listener learning and signed-out state carry are not built. Build 12 (`1.1 (507362)`, `b9c5da329`) is the TestFlight baseline.'
    main_uncertainty: 'Whether listen/skip and clip-length forecasts settle enough volume to beat static clip rules, and whether signed-out state carry can merge readable/editable local text into a computer without conflicts or hidden dossiers.'
    next_observation: 'Inspect the current `autoradio` desk manifest and write the failed-state list for R1 desk promotion and R2 forecast/outcome wiring.'
  blocker_or_risk: 'No blocking owner decision. Implementation touches desk custody and personal privacy boundaries and needs red two-seat review; launch volume for listener outcomes may be low before marketing.'
  next_action: 'Start R1 desk promotion; define the Seam 1 Listener Feedback Event with K13 and expiry/settlement policy with K9.'
receipts: []
---

# K14 — Track 2: Autoradio Desk Promotion & K9 Listener Learning

Standing: governing | kind: wanted | settled-by: owner roadmap ruling 2026-12-19

Track 2 of the owner's 2026-12-19 product sequence to marketing, run in
parallel beside K9 and K13/K15/K16.

## Scope and seams

- Promote `autoradio` from a 2-route manifest to a four-stroke desk in the
  Choir computer (forecast, outcome, lesson, trust) on the K9 hypergraph.
- Learn content-driven clip length and listen-versus-skip taste from real
  listener outcomes (clip length band, actual seconds heard, skip/cut).
- Carry signed-out listener state into an attached Choir computer as readable,
  editable personal text; no hidden dossiers.
- **Seam 1 (Listener Feedback Event):** consumes canonical listener feedback
  emitted by K13's phone/Exact path without coupling phone code to K9 storage
  or K16 engagement.
- **Seam 3 (Take & Distribution Draft API):** hands take candidates to K16's
  unified Takes + distribution desk behind supervised approval.
