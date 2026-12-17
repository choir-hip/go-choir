---
definition_version: 7
readiness: executable
review:
  reviewer: owner (2026-12-16 direct ratification of docs/learning-engine.md and docs/design/world-machine-spec-2026-12-10.md at 691933046)
  frozen_ref: 6919330460552190c7b90057ae17e8c68fd344d4
  verdict: accept
  evidence_ref: docs/design/world-machine-spec-2026-12-10.md
start:
  captured_at: 2026-12-16T07:46Z
  source:
    canonical_ref: origin/main 691933046
    deploy_identity: staging on 6b4f4b2a986bea6629e269a8963d1c0f91eba0f4 (verified HTTP 200 via https://choir.news)
  worktrees:
    - path: /Users/wiz/Dev/go-choir
      status: dirty
      class: generated_temp
      owner: primary checkout (.cloudflare/ untracked only)
      touch: read_only
      recovery: leave .cloudflare/ untouched; never commit in primary checkout
    - path: origin/lane/paper-contract, paper-st1-st2, paper-st5, paper-st3a
      status: clean
      class: other_agent_wip
      owner: 2026-12-09 SPINE.v3 pass (superseded by hypergraph machine spec)
      touch: read_only
      recovery: document as superseded in WM0; do not delete remote branches without owner word
finish:
  deliver: The unified four-stroke world-machine learning engine is formally verified, built on one shared hypergraph primitive, and running autonomously on staging across the Choir software (lane-CI) beat, the Methods desk, the capture desk, and the Autopaper newsroom tree — improving real forecast skill over time with honest receipts and zero silent drift.
  artifact: Updated FourStroke.tla + passing TLC proof; unified hypergraph & four-stroke runtime (`entity`, `source`, `mentions`, `event`, `joins`, `backs`, `claim`, `cites`, `horizon_settlement`), bundled REPL verbs, live Choir software + Methods beats, capture local-region compression + Texture compression scoring, hierarchical Autopaper newsroom (`front` -> `beats`/`offbeats` -> `story` Texture sub-RLMs) with multi-horizon prominence and Choir self-citation, plus calibrated trust dialing and the personal anonymous-aggregate seam.
  acceptance:
    - action: run TLC on updated docs/evidence/four-stroke-tla-2026-12-10/FourStroke.tla covering strict per-source L4, grace-buffered L3 settlement, and exhaustive supersession
      proves: zero unseeded invariant violations across the checked state space and all seeded defects still fail
      evidence_class: formal model check (TLC2)
    - action: deploy Phase 1 (WM1-WM3) and evaluate 7 live days (n >= 30) of Choir software beat forecasts on lane/* first CI runs via read-only replay script
      proves: unified hypergraph primitive + REPL bundling + world-model lessons beat the running base rate by >= 0.02 Brier on a real un-flatterable stream (claim 20261216T0746Z-world-machine-phase1-beats-base-rate-on-lane-ci)
      evidence_class: deployed proof on staging + reproducible replay count
    - action: run drill-account (d@e) proof of capture local-region collision, Texture compression scoring (raw reads > 0), and hierarchical front -> beat/offbeat -> story Texture sub-RLMs with multi-horizon prominence and Choir self-citation under L9 underlying-outlet corroboration
      proves: Autopaper runs end-to-end on the exact same hypergraph primitive with rising Choir self-citation, working self-vs-external difference feedback, and intact 2-outlet corroboration
      evidence_class: deployed proof on staging (d@e drill + read-only paper inspection)
    - action: run drill-account (d@e) crash-boot and planned-restart drills across active forecasts, grace-buffered horizon settlements, and bootstrap steps
      proves: L6 restart safety holds in production (crash boots resume nothing; planned marker boots run each unstored step once)
      evidence_class: deployed proof on staging (d@e only)
    - action: verify capture-trust raw-read dialing (never hitting zero), corpus reputation aggregation, learned carry/exercise scoring, and personal-computer explicit-publish + opt-in anonymous aggregate statistics boundary on drill account
      proves: Phase 3 calibration and human-privacy boundaries enforce end-to-end
      evidence_class: deployed proof on staging (d@e only)
  rollback: Each station lands independently behind review and CI and reverts cleanly by commit revert. Append-only hypergraph events, sources, citations, and horizon settlements are exempt from destructive delete on revert; a revert stops writing new records and leaves existing stores readable.
  landing:
    required: true
    environment: staging
    required_receipts: [pushed_commit, ci, deploy, environment_identity, deployed_acceptance]
value:
  better_means: Real forecast Brier skill improves over running base rates across live software CI runs and multi-horizon Autopaper prominence/nowcasting, self-versus-external score differences produce world-model lessons that measurably reduce repeat misses, Choir self-citation rises from near zero, and calibrated capture trust increases total sources synthesized per story while keeping raw reads strictly positive.
  goodharting_would_be: Declaring a station done from local tests or code existing without deployed receipts; building mock islands or separate tables that do not unify onto the hypergraph; letting unverified self-scores act as sole trust authority; dropping Texture raw reads to zero; counting a cited Choir story as a fresh independent outlet to bypass L9; shipping subjective 1-10 importance alongside prominence; or writing design docs outside the repository.
homotopy:
  realism_axis: One shared hypergraph primitive progressing continuously from formal TLA+ verification (Phase 0) -> fast un-flatterable lane-CI & Methods beat (Phase 1) -> capture local-region compression + full Autopaper newsroom tree (Phase 2) -> calibrated trust dialing, corpus reputation, learned carry/exercise, and personal aggregate seam (Phase 3).
boundaries:
  mutation_class: red
  authority_sources:
    - 'Owner ratification 2026-12-16 (origin/main 691933046): docs/learning-engine.md and docs/design/world-machine-spec-2026-12-10.md'
    - 'Verbatim owner notes 2026-12-09/10: docs/design/owner-rulings-2026-12-09.md'
    - 'Owner instruction 2026-12-16: "this should be a throughline mission, and the active mission in the campaign" and "stick to the learning engine for now. its the real core, the part that needs to be derisked"'
  must_preserve:
    - 'Laws L1-L9 in docs/design/world-machine-spec-2026-12-10.md (strict per-source L4, grace-buffered L3, L6 crash-never-resumes / planned-marker-once, L9 >= 2 independent original outlets with cited Choir stories counted strictly as their underlying outlets)'
    - 'No hidden dossiers on humans (all user personalization lives on the user''s computer as readable, editable text)'
    - 'Texture desks never stop reading raw sources (raw share > 0)'
    - 'Adversarial drills run on d@e only, never on the paper or owner''s computer'
    - 'Every doc and spec lives in the repository (zero out-of-repo design drift)'
    - 'Honest reporting: never claim done without running and observing the check pass'
  excluded:
    - Autoradio mobile/Exact fixes and upgrades (parked until the learning engine is running autonomously)
    - Any separate idea-supervision UI track (Texture already is the idea-supervision UI)
    - Full counterfactual reflexive scoring math and timelock encryption crypto (keep clean intervention_mode and separable envelope/payload seams only)
    - Deleting remote branches of superseded Dec 9 SPINE.v3 lanes without explicit owner approval
  protected_surfaces:
    - Texture canonical writes and revisions
    - Computer event tape, hypergraph event store, and replay/projection boundaries
    - Desk REPL execution kernel, reducer, and custody/lease gates
    - Guest-security and host-relay paths (require Security-Effect and backed Security-Effect-Reviewed-By trailers)
stations:
  - id: WM0
    name: Formal TLA+ proof update and SPINE.v3 lane retirement
    scope: Update docs/evidence/four-stroke-tla-2026-12-10/FourStroke.tla for strict per-source L4, grace-buffered L3 horizon settlement, and exhaustive supersession; run TLC to pass; update docs/evidence/four-stroke-tla-verification-2026-12-10.md and document the 4 superseded Dec 9 SPINE.v3 lanes.
    class: yellow
    review: none
    depends_on: []
    carrier: lane k9-wm0-tla-proof
    status: proved
  - id: WM1
    name: Unified hypergraph and four-stroke storage primitive
    scope: Implement the append-once hypergraph relations (entity incl. desks, source, mentions, event with intervention_mode + separable envelope/payload, joins, backs, claim, cites, horizon_settlement after grace buffer) and pure derived views (per-source check, co-occurrence, virtual vector edges, neighborhood query, self-vs-external difference, world-model lessons, source trust) with replay equivalence tests.
    class: red
    review: two seats
    depends_on: [WM0]
    carrier: origin/main 123227c4c (CI 49761113670, deploy 49764371407)
    status: proved
  - id: WM2
    name: REPL four-stroke bundling and explicit code concept
    scope: Bundle the four strokes into ordinary REPL actions (read/retrieve/search, delegation, report/reply, Texture write, child spawn with parent lessons, wake-end lesson, reliance trust), elevate four-stroke learning as an explicit code concept alongside protocol compatibility, and remove generic direct graph writes.
    class: red
    review: two seats
    depends_on: [WM1]
    carrier: origin/main fab64d0c5 (CI 49783464837, deploy 49786469236)
    status: landed
  - id: WM3
    name: Choir software (lane-CI) beat and Methods desk live loop
    scope: 'Wire the Choir software beat (keyed on operational handles: gates, manifests, jobs, tests, hosts) and the read-bounded Methods desk onto WM1/WM2, measuring live Brier skill and feedback-view effectiveness on lane/* CI runs to course-correct before Phase 2.'
    class: orange
    review: one seat
    depends_on: [WM1, WM2]
    carrier: origin/main 0f60fde18 (WM3a CI 49774868387, deploy 49779354882) + 10d411773 (WM3b CI 49793826347, deploy 49796593023)
    status: landed
  - id: WM4
    name: Capture desk local-region compression and Texture scoring
    scope: Wire capture desk to load local-region committed nowcasts/forecasts/claims/entities, self-score its reads, and write structured neighborhood collisions (confirms/adds/repeats/contradicts); wire Texture desks to score capture compression against raw text while keeping raw reads > 0.
    class: red
    review: two seats
    depends_on: [WM1, WM2]
    carrier: origin/main 89cea0f7d (CI 49803884659, deploy 49807827973) + proved live on d@e 2026-12-17 (30 captures, 25 collisions across all four relations, 47 texture_vs_capture raw-text scores; ledger)
    status: proved
  - id: WM5
    name: Hierarchical Autopaper newsroom tree (front, beats, offbeats, stories)
    scope: Wire persistent addressable sub-RLM tree (front -> beats + offbeats -> story Texture sub-RLMs) on the shared hypergraph; parent forecast sets ground, surprises cast down, emergent sub-beats from offbeats; front taught by beats and world (never directly by reader attention); crash-safe marker-backed bootstrap.
    class: red
    review: two seats
    depends_on: [WM4]
    carrier: origin/main 8e89cfb16 (CI 49813787106, deploy 49817784607)
    status: landed
  - id: WM6
    name: Multi-horizon prominence, overlapping stories, self-citation, and L9 gate
    scope: Replace subjective 1-10 importance with multi-horizon prominence forecasts across past/nowcast/forecast tenses; enable overlapping beat stories citing and transcluding Choir Textures and retrievable predictions; enforce L9 underlying-outlet corroboration counting; stack late citations lazily until queried.
    class: orange
    review: one seat
    depends_on: [WM5]
    carrier: origin/main 6f019c6f3 (CI 49824355401, deploy 49827782977)
    status: landed
  - id: WM7
    name: Calibrated capture-trust dialing, corpus reputation, and learned carry/exercise
    scope: Wire capture-trust raw-read share dialing (strictly > 0 floor), corpus-as-entity trust-weighted aggregate forecasts and reputation, and learnable options-space carry-vs-exercise scoring curve.
    class: orange
    review: one seat
    depends_on: [WM3, WM6]
    carrier: origin/main 993da87bf (CI 49832887998, deploy 49835925047)
    status: landed
  - id: WM8
    name: Personal computer privacy boundary and anonymous aggregate seam
    scope: Enforce explicit-publish-only content boundary between personal computers and shared graph, keep all user personalization as readable editable local text, and add the opt-in anonymous aggregate statistics seam.
    class: red
    review: two seats
    depends_on: [WM1, WM7]
    carrier: origin/main 099620c8b (CI 49850444841, deploy 49853224807)
    status: landed
decisions_for_the_owner: []
owner_rulings:
  - on: 2026-12-16
    decision: visibility (no hidden dossiers vs desk feedback)
    said: '"no hidden dosiers" is about not tracking humans. all user personalization is done on their own computer, in files and represented as readable, intelligible, editable text. now, the question of the kind of feedback that desks get is important. the answer is, what feedback helps them improve going forward?'
  - on: 2026-12-16
    decision: lessons vs trust
    said: 'lessons arent about source reliability, but about world modeling. trust is about sources. there is some crossover insofar as media institutions or deceptive public figures become the story of course... this is the essence of the learning engine. that leans towards option a, i believe.'
  - on: 2026-12-16
    decision: horizon settlement on late attachment (L3)
    said: 'hmm, option b is simpler, but some kind of predictive advanced scoring is smarter. we can start simple'
    read_as: Start with a short grace buffer after the horizon before stamping horizon_settlement once, keeping raw append-only sources so smarter retroactive/predictive scoring can layer on later.
  - on: 2026-12-16
    decision: hypergraph cites, underlying-outlet L9, and capture desk scope
    said: '1 yes. ... yeah that feels right.'
    read_as: Keep stored cites(event, event); count a cited Choir story strictly as its underlying external outlets under L9; capture desk self-scores its reads and writes structured neighborhood collisions while Texture desks score capture compression against raw text.
  - on: 2026-12-16
    decision: personal privacy boundary and reflexive/sealing seams
    said: '1. anon aggregate statistics, yes. 2. yes, just keep clean seams'
  - on: 2026-12-16
    decision: execution order, focus, and idea-supervision UI
    said: 'idea supervision ui is texture... no need to worry about that as a separate thing. and i want to go aggressive with a hybrid of option a and option b. we should build everything, but do so in a way that lets us gain feedback and course correct as we build. ... so we should stick to the learning engine for now. its the real core, the part that needs to be derisked. ... this should be a throughline mission, and the active mission in the campaign.'
now:
  status: working
  slice: 'WM0, WM1 and WM4 proved; WM2, WM3, WM5-WM8 landed. GITHUB_ACTIONS_TOKEN loaded on Node B (5000/day) and K9 7-day lane-CI Brier clock armed on d@e 2026-12-17T04:02:10.772287Z (schedule_id lane-ci, generation 1, interval 300s, active; 4 polls, 0 errors, 35 completed_saved; awaits 7 live days and n >= 30). d@e staging drills ran live: WM4 proved; WM5-WM8/WorldView exercised with recorded gaps/defects; L6 chaos --execute refused pre-flight paper_health 000.'
  source_ref: origin/main c17026300
  deploy_identity: 'staging https://choir.news on c170263001470679805a7025e9fa7d962e308edd (deployed 2026-12-17T03:17:35Z; HTTP 200 /health). d@e guest refreshed 2026-12-17T04:01:42Z to c1702630, then clean-rebase applied layered build 2ceefab3d41080f248c00b771c14159e22d45990 (built_at 20261217024410, deployed_commit c1702630) at 04:11:50Z; see problem doc for site selfdev defects.'
  candidate:
    id: none
    state: none
    ref: none
    base: none
    digest: none
    scope: []
  conjecture:
    id: WM-1
    calibration_claim: 20261216T0746Z-world-machine-phase1-beats-base-rate-on-lane-ci
    claim: Building the unified hypergraph and bundled four-stroke REPL primitive and running it live on the Choir lane-CI beat + Methods desk beats the running base rate by >= 0.02 Brier over 7 days (n >= 30) without second-half degradation, validating the primitive before Phase 2 cuts over Autopaper.
    test: Read-only replay script over the append-once hypergraph store after 7 live days of WM3 on staging.
    edge: independence
    delta_o: Exclude mechanical pre-review missing-trailer refusals and score strictly chronological first CI runs so persistence or static lookups cannot flatter the Brier score.
    scope_if_supported: Operational software CI forecasting on the unified hypergraph primitive; Phase 2 still independently tests Autopaper capture compression and multi-horizon prominence.
    status: active
    evidence_refs:
      - docs/evidence/four-stroke-tla-verification-2026-12-10.md
  decision:
    what: Execute the unified four-stroke world-machine learning engine in four ordered, verified phases (WM0 -> WM1-WM3 -> WM4-WM6 -> WM7-WM8) as the active mission (K9) in the campaign, keeping Autoradio parked until the learning engine runs autonomously.
    kind: architecture
    status: settled
    evidence_ref: docs/design/world-machine-spec-2026-12-10.md
    owner_ratification_ref: origin/main 691933046 (owner ratification 2026-12-16)
  belief:
    believed_state: 'All 9 stations of K9 (WM0 through WM8) cleared review, landed on origin/main and deployed to staging (https://choir.news at c1702630). WM0, WM1 and WM4 are proved with deployed receipts; WM2, WM3, WM5-WM8 remain honestly landed. GITHUB_ACTIONS_TOKEN is loaded on Node B (03:48:44Z, 5000/day) and the 7-day lane-CI Brier clock is armed and running on d@e: POST /api/worldmachine/ci-schedule 2026-12-17T04:02:10.772287Z returned active=true schedule_id=lane-ci generation=1 interval=300s, next_due updated to 04:28:39Z; 4 live polls all errors=0, completed_saved=35 (gateway lane_runs upstream=200 at 04:02:12, 04:10:35, 04:18:08, 04:23:39), 0 forecasts issued yet because first poll saw only completed historical runs. d@e live drills exercised all four registered worldmachine routes, live capture collisions (30 captures, 25 collisions: adds 18, confirms 3, repeats 1, contradicts 3), texture_vs_capture raw-text scoring (47 events; desk:texture raw_audited 17/30 ratio 0.5667, floor 0.05, recommended share 0.3926), tree (front -> offbeats -> 15 story sub-RLMs, 0 beats), WM8 consent toggle/restore, and derived views. WM5-WM8 are not proved: no beats/ground-surprise casts/emergent promotions, no prominence forecasts/self-citation/public L9 corroboration, carry weight not learned (0 settled chains), and My notebook revision edit failed 409 lifecycle has no open Texture target work item; L6 chaos execute aborted pre-flight paper_health 000 and d@e on Node A reports stale compute/status hibernated + recovery 502.'
    main_uncertainty: 'Whether live 7-day lane/* first CI runs supply n >= 30 settled forecasts and beat the running base rate by >= 0.02 Brier without second-half degradation; whether compute-status/site refresh, clean-rebase route projection, notebook edit, and L6 harness defects are fixed without weakening staging safety.'
    next_observation: 'Evaluate the armed 7-day clock after 2026-12-24T04:02:10Z with scripts/prove-wm3-lane-ci over live GET /api/worldmachine/replay; rerun WM5-WM8 and L6 drills after defects are repaired.'
  blocker_or_risk: 'GITHUB_ACTIONS_TOKEN is no longer a blocker. Residual risks/findings: (1) d@e is placed on Node A and home compute/status reports state hibernated with POST /api/compute/recovery 502 despite a live guest; Node B ownerships do not map its running firecracker (scripts/chaos assumes Node B). (2) Stuck clean-rebase operations on site d@e pin deploy refresh/actor work (guest apply attempts spent; site route projection 403 this route is not relayed to home); two stale ops were closed by owner abandon on 2026-12-17, recorded in docs/problems/k9-dae-staging-drills-hit-stale-selfdev-ops-and-notebook-edit-refusal-2026-12-17.md. (3) POST /api/texture/documents/2d3abb59.../revisions for My notebook returns 409 lifecycle has no open Texture target work item, blocking the promised editable-text round-trip; readable_text remains unchanged (sha256 3d305520...). (4) L6 chaos --execute aborted at pre-flight paper_health expected 200 actual 000 (artifacts recorded; dry-runs had passed at 04:06). (5) WM6 has 0 prominence events and 0 self-citation (owner_private Texture revisions excluded from L9; 0 underlying outlets); WM7 LearnCarryWeight fallback 0.5 learned=false (0 settled chains).'
  next_action: 'Keep the 7-day lane-CI clock running and evaluate after 2026-12-24T04:02:10Z; repair the recorded site selfdev, compute-status, notebook-edit and chaos-host defects; then rerun WM5-WM8 and L6 staging acceptance drills on d@e.'
receipts:
  - id: ratify-2026-12-16
    boundary: define
    identity: origin/main 691933046
    proof_refs:
      - docs/learning-engine.md
      - docs/design/world-machine-spec-2026-12-10.md
      - docs/design/owner-rulings-2026-12-09.md
      - docs/evidence/four-stroke-tla-verification-2026-12-10.md
      - docs/evidence/choir-self-citation-baseline-2026-12-09.md
    rollback_ref: revert 691933046 and 08175a245
    disposition: all eight open design questions ratified and reconciled in-repo
  - id: WM0
    boundary: define
    identity: origin/main 3d6ddaf0f (FourStroke.tla + verification evidence)
    proof_refs:
      - docs/evidence/four-stroke-tla-2026-12-10/FourStroke.tla
      - docs/evidence/four-stroke-tla-verification-2026-12-10.md
    rollback_ref: revert 3d6ddaf0f
    disposition: proved — sup_ok (12.79M states), boot_chain_ok (6.16M states), boot_full_ok (96.73M states) PASS; 5/5 seeded defects caught; 4/4 reachability probes hit; 4 Dec 9 SPINE.v3 lanes audited and marked superseded
  - id: WM1
    boundary: deploy
    identity: origin/main 123227c4c01cd59f748c79ee2102211857d9bb04
    proof_refs:
      - internal/worldmachine/worldmachine_test.go
      - internal/objectgraph/wm_backend.go
      - docs/changes/2026-12-16-k9-wm1-unified-hypergraph-four-stroke-primitive.md
    rollback_ref: revert 123227c4c
    disposition: proved — lane CI 49761113670 (30/30 green), Seat 1 Hydrogen + Seat 2 Sonnet 5.5 both CLEAR, main deploy 49764371407 green (Node B + Node A), live https://choir.news/health confirmed 123227c4c at 2026-12-16T09:39:34Z
  - id: WM2
    boundary: deploy
    identity: origin/main fab64d0c54ad5653afbcfa409b4f3ec7cc1d90d7
    proof_refs:
      - internal/agentcore/wm_bundle.go
      - docs/changes/2026-12-16-k9-wm2-repl-four-stroke-bundling.md
    rollback_ref: revert fab64d0c5
    disposition: landed & deployed — two-seat RED CLEAR (Hydrogen + Sonnet 5.5), lane CI 49783464837 green, main deploy 49786469236 green (Node B + Node A), deskprotocol 21.0.0
  - id: WM3
    boundary: deploy
    identity: origin/main 0f60fde18 (WM3a) + 10d411773 (WM3b)
    proof_refs:
      - internal/worldmachine/laneci
      - internal/agentcore/wm_ci_schedule.go
      - scripts/prove-wm3-lane-ci
      - docs/changes/2026-12-16-k9-wm3a-github-actions-gateway-and-laneci-replay.md
      - docs/changes/2026-12-16-k9-wm3b-lane-ci-methods-and-replay-route.md
      - docs/definitions/choir-world-machine-learning-engine-2026-12-16.ledger.md
    rollback_ref: revert 10d411773 and 0f60fde18
    disposition: landed & deployed — WM3a CI 49774868387 / deploy 49779354882; WM3b two-seat RED CLEAR, CI 49793826347 / deploy 49796593023 (Node B + Node A), deskprotocol 22.0.0; GITHUB_ACTIONS_TOKEN loaded on Node B 2026-12-17T03:48:44Z; 7-day Brier clock armed on d@e 2026-12-17T04:02:10.772287Z (schedule lane-ci, gen 1, 300s, active; 4 polls, 0 errors, completed_saved 35, replay 35 outcomes); awaits 7 live days and n >= 30
  - id: WM4
    boundary: deploy
    identity: origin/main 89cea0f7dd0b
    proof_refs:
      - internal/agentcore/wm_capture.go
      - internal/worldmachine/capture.go
      - docs/changes/2026-12-16-k9-wm4-capture-compression-and-texture-scoring.md
      - docs/definitions/choir-world-machine-learning-engine-2026-12-16.ledger.md
    rollback_ref: revert 89cea0f7dd0b
    disposition: 'proved — two-seat RED rev2 CLEAR (Hydrogen + Sonnet 5.5), lane CI 49803884659 green, main deploy 49807827973 green (Node B + Node A), verified https://choir.news/health 200 OK at 2026-12-16T13:49:24Z; live d@e staging drill 2026-12-17: 30 captures, 25 collisions from live source polls (adds 18, confirms 3, repeats 1, contradicts 3), 47 texture_vs_capture raw-text scores (desk:texture raw_audited 17/30 ratio 0.5667, recommended share 0.3926, floor 0.05); source schedules restored stopped, 30 capture reads/self-scores, 14 outcome events, 25 collisions and 22 texture revisions in replay; see ledger.'
  - id: WM5
    boundary: deploy
    identity: origin/main 8e89cfb16361
    proof_refs:
      - internal/worldmachine/newsroom.go
      - internal/agentcore/api_worldmachine.go
      - docs/changes/2026-12-16-k9-wm5-hierarchical-autopaper-newsroom-tree.md
    rollback_ref: revert 8e89cfb16361
    disposition: landed & deployed — two-seat RED rev3 CLEAR (Hydrogen + Sonnet 5.5), lane CI 49813787106 green, main deploy 49817784607 green (Node B + Node A), verified https://choir.news/health 200 OK at 2026-12-16T14:31:16Z
  - id: WM6
    boundary: deploy
    identity: origin/main 6f019c6f3e00
    proof_refs:
      - internal/agentcore/wm_horizon_sweep.go
      - internal/agentcore/story_publish.go
      - docs/changes/2026-12-16-k9-wm6-prominence-self-citation-and-l9-gate.md
    rollback_ref: revert 6f019c6f3e00
    disposition: landed & deployed — Seat 2 Orange rev2 CLEAR (Sonnet 5.5), lane CI 49824355401 green, main deploy 49827782977 green (Node B + Node A), deskprotocol 22.1.0 + frontend SDK 2.6.0, verified https://choir.news/health 200 OK at 2026-12-16T15:16:20Z
  - id: WM7
    boundary: deploy
    identity: origin/main 993da87bf731
    proof_refs:
      - internal/worldmachine/calibration.go
      - docs/changes/2026-12-16-k9-wm7-capture-dialing-corpus-reputation-and-carry-exercise.md
    rollback_ref: revert 993da87bf731
    disposition: landed & deployed — Seat 2 Orange rev2 CLEAR (Sonnet 5.5), lane CI 49832887998 green, main deploy 49835925047 green (Node B + Node A), verified https://choir.news/health 200 OK at 2026-12-16T15:56:06Z
  - id: WM8
    boundary: deploy
    identity: origin/main 099620c8b6907cac58d99aff76a5fc00657b4e6c
    proof_refs:
      - internal/platform/wm_anon_aggregates.go
      - internal/agentcore/personalization_text.go
      - docs/changes/2026-12-16-k9-wm8-personal-privacy-boundary-and-anon-aggregates.md
      - docs/problems/k9-dae-staging-drills-hit-stale-selfdev-ops-and-notebook-edit-refusal-2026-12-17.md
    rollback_ref: revert 099620c8b690 and bf749feedf1f
    disposition: 'landed & deployed — two-seat RED rev2 CLEAR (Hydrogen + Sonnet 5.5) + Seat 2 delta CLEAR, lane CI 49850444841 green, main deploy 49853224807 green (Node B + Node A), verified https://choir.news/health 200 OK at 2026-12-16T17:17:56Z; live d@e drill 2026-12-17 verified consent default opt-out, min_k 4 -> 400, POST opt-in/DELETE opt-out restored default and readable_text unchanged (sha256 3d305520...), owner-acts/texture-publish mint 200, public edge internal routes 403; My notebook revision POST failed 409 lifecycle has no open Texture target work item (not proved; see problem doc).'
  - id: K9-dae-staging-2026-12-17
    boundary: deploy
    identity: 'https://choir.news c170263001470679805a7025e9fa7d962e308edd; d@e computer-59c902c5d46caecc0a180a8557164e72 guest layered 2ceefab3d41080f248c00b771c14159e22d45990'
    proof_refs:
      - docs/definitions/choir-world-machine-learning-engine-2026-12-16.ledger.md
      - docs/problems/k9-dae-staging-drills-hit-stale-selfdev-ops-and-notebook-edit-refusal-2026-12-17.md
      - internal/worldmachine/capture.go
      - internal/agentcore/wm_ci_schedule.go
    rollback_ref: revert this docs commit; receipt only, no runtime behavior changed
    disposition: 'd@e staging drills executed 2026-12-17: WM4 proved; WM5-WM8/WorldView exercised with recorded gaps; lane-ci schedule armed 04:02:10Z and 4 live polls errors 0; L6 chaos --execute aborted pre-flight paper_health 000 (dry-run passed 04:06); see ledger.'
---

# The world machine: unified four-stroke learning engine (K9)

Standing: governing | kind: decided | settled-by: owner ratification 2026-12-16 (origin/main 691933046) and instruction to make this the active throughline mission in the campaign

Active mission **K9** of [the campaign](choir-campaign-2026-11-27.md), superseding
[K8 (learning and trust)](../archive/definitions/choir-learning-trust-2026-12-08.md) while keeping
K8's landed foundations (`G7` rectified in [docs/learning-engine.md](../learning-engine.md),
`G10` slice 1 in `internal/messagekinds`, and `G2a`/`G1` step 1b in `7a04185c2`).

Run with `/goal docs/definitions/choir-world-machine-learning-engine-2026-12-16.md`.
History of state transitions goes in
[choir-world-machine-learning-engine-2026-12-16.ledger.md](choir-world-machine-learning-engine-2026-12-16.ledger.md).

## Execution cadence

1. **Phase 0 (`WM0`):** Close the two TLC findings formally (`L4` strict per-source matching, `L3` grace-buffered settlement) plus exhaustive supersession in `FourStroke.tla`, and formally document the 4 parked Dec 9 `SPINE.v3` lanes as superseded.
2. **Phase 1 (`WM1`–`WM3`):** Build the single unified hypergraph & four-stroke primitive, bundle the four strokes into REPL actions, and prove real Brier skill live on the Choir lane-CI beat + Methods desk before cutting over Autopaper.
3. **Phase 2 (`WM4`–`WM6`):** Wire capture local-region compression, Texture compression scoring (raw reads > 0), the hierarchical Autopaper newsroom tree (`front` -> `beats`/`offbeats` -> `story` Texture sub-RLMs), multi-horizon prominence, overlapping stories with Choir `cites`/transclusion + underlying-outlet `L9` gate, and lazy late-citation stacking onto the exact same primitive.
4. **Phase 3 (`WM7`–`WM8`):** Wire capture-trust raw-read dialing, corpus reputation aggregation, learnable carry-vs-exercise curve, and the personal computer explicit-publish + opt-in anonymous aggregate statistics boundary.
