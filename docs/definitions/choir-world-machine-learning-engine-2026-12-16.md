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
  deliver: The unified four-stroke world-machine learning engine is formally verified, built on one shared hypergraph primitive, and running autonomously on staging across the Choir software (lane-CI) beat, the Methods desk, and ONE consolidated Autopaper pipeline — achieving 10-16x distinct, independently supported, materially useful publication throughput at unchanged free-tier-primary token spend by making every intelligence-spending decision (corroboration search, story open/feed, Research cast, Texture revision depth, source polling, free-pool routing) a calibrated four-stroke forecast with honest receipts and zero silent drift.
  artifact: Updated FourStroke.tla + passing TLC proof; unified hypergraph & four-stroke runtime (`entity`, `source`, `mentions`, `event`, `joins`, `backs`, `claim`, `cites`, `horizon_settlement`), bundled REPL verbs, live Choir software + Methods beats, capture local-region compression + Texture compression scoring, hierarchical Autopaper newsroom (`front` -> `beats`/`offbeats` -> `story` Texture sub-RLMs) with multi-horizon prominence and Choir self-citation, ONE consolidated Four-Stroke Capture Router + 1-source host corroboration search + corpus-first Texture / explicit-gap Research + append-only `LearningRecord` + pure-Go `webxtract` (`html2+`) + closed-loop polling/routing adaptation feeding the two-tier Choir Desk Exact Texture.
  acceptance:
    - action: run TLC on updated docs/evidence/four-stroke-tla-2026-12-10/FourStroke.tla covering strict per-source L4, grace-buffered L3 settlement, and exhaustive supersession
      proves: zero unseeded invariant violations across the checked state space and all seeded defects still fail
      evidence_class: formal model check (TLC2)
    - action: deploy Phase 1 (WM1-WM3) and evaluate 7 live days (n >= 30) of Choir software beat forecasts on lane/* first CI runs via read-only replay script
      proves: unified hypergraph primitive + REPL bundling + world-model lessons beat the running base rate by >= 0.02 Brier on a real un-flatterable stream (claim 20261216T0746Z-world-machine-phase1-beats-base-rate-on-lane-ci)
      evidence_class: deployed proof on staging + reproducible replay count
    - action: measure live Autopaper throughput, inference efficiency, quality, and Brier calibration over comparable full news cycles after WM9-WM12 deploy (with scripts/check-live-paper-health exiting 0 and unchanged authorized paid spend)
      proves: 10-16x gain in distinct, independently supported (Law L9), materially useful publications/hour (~20/hr from ~2/hr baseline) driven by production quality efficiency (~22 calls/pub vs ~363/pub observed, rising qualified corroborated opportunities/hr, falling post-draft holds & wasted Research loops, settled non-actions, and positive Brier skill over base rate)
      evidence_class: deployed proof on staging (live Node B paper telemetry + replayable LearningRecord scorecard)
    - action: run drill-account (d@e) proof of capture local-region collision, Texture compression scoring (raw reads > 0), single Capture Router + crash-safe 1-source host search (duplicate arrivals, wire syndication, Choir transclusion, recursive search prevention), and hierarchical front -> beat/offbeat -> story Texture sub-RLMs with multi-horizon prominence and Choir self-citation under L9 underlying-outlet corroboration
      proves: Autopaper runs end-to-end on one unified hypergraph and one routing authority with 0 legacy management_task intake runs, rising Choir self-citation, working self-vs-external difference feedback, and intact 2-outlet corroboration
      evidence_class: deployed proof on staging (d@e drill + read-only paper inspection)
    - action: run drill-account (d@e) crash-boot and planned-restart drills across active forecasts, pre-dispatch 1-source search entitlements, grace-buffered horizon settlements, and bootstrap steps
      proves: L6 restart safety holds in production (crash boots resume nothing and never blindly re-dispatch external searches; planned marker boots run each unstored step once)
      evidence_class: deployed proof on staging (d@e only)
    - action: verify capture-trust raw-read dialing (never hitting zero), corpus reputation aggregation, learned carry/exercise scoring, personal-computer explicit-publish + opt-in anonymous aggregate statistics boundary, and the two-tier Choir Desk disclosure fence (zero PII or exact live ops in public tier)
      proves: Phase 3-4 calibration and human/operational privacy boundaries enforce end-to-end
      evidence_class: deployed proof on staging (d@e only)
  rollback: Each station lands independently behind review and CI and reverts cleanly by commit revert. Append-only hypergraph events, sources, citations, horizon settlements, and LearningRecords are exempt from destructive delete on revert; a revert stops writing new records and leaves existing stores readable.
  landing:
    required: true
    environment: staging
    required_receipts: [pushed_commit, ci, deploy, environment_identity, deployed_acceptance]
value:
  better_means: Distinct, independently supported (Law L9), materially useful publications per hour rise 10-16x at unchanged authorized paid spend because every intelligence-spending action (1-source search, story open/feed, Research cast, Texture revision, source poll, free-pool route) is governed by a calibrated four-stroke expected-value forecast; calls, uncached tokens, and slot-minutes per published story fall sharply; real forecast Brier skill beats base rates across lane-CI, operational allocation, and multi-horizon Autopaper prominence; self-vs-external score differences produce world-model lessons that cut repeat misses; Choir self-citation rises; and raw source reads stay strictly positive.
  goodharting_would_be: Inflating publication count by splitting stories, republishing minor edits, or relaxing Law L9 2-outlet corroboration; validating a spontaneous-corroboration forecast with a search-discovered capture; dropping non-action (quiet/parked) settlements so missed stories vanish; expanding paid token spend instead of fixing architectural waste; declaring a station done from local tests without deployed receipts or scripts/check-live-paper-health exit 0; building overlapping routers or separate analytics DBs outside the hypergraph/commitment tape; dropping Texture raw reads to zero; leaking PII or exact live host/VM ops into the public Choir Desk tier; or keeping arbitrary invented call/rate limits instead of expected-value forecasts and the learned pacer.
homotopy:
  realism_axis: One shared hypergraph primitive progressing continuously from formal TLA+ verification (Phase 0) -> fast un-flatterable lane-CI & Methods beat (Phase 1) -> capture local-region compression + Autopaper newsroom tree (Phase 2) -> calibrated trust dialing & personal aggregate seam (Phase 3) -> One-System 10-16x Four-Stroke production-efficiency consolidation, deletion of overlapping routers, pre-Jev webxtract extraction, and two-tier Choir Desk projection (Phase 4).
boundaries:
  mutation_class: red
  authority_sources:
    - 'Owner ratification 2026-12-16 (origin/main 691933046): docs/learning-engine.md and docs/design/world-machine-spec-2026-12-10.md'
    - 'Verbatim owner notes 2026-12-09/10: docs/design/owner-rulings-2026-12-09.md'
    - 'Owner instruction 2026-12-16: "this should be a throughline mission, and the active mission in the campaign" and "stick to the learning engine for now. its the real core, the part that needs to be derisked"'
    - 'Owner rulings 2026-12-22: One Optimal System deleting overlapping capture routers; stay free-tier primary with paid as backup; 10-16x throughput via production quality efficiency governed by the four-stroke learning engine; two-tier public vs private Choir Desk disclosure boundary'
  must_preserve:
    - 'Laws L1-L9 in docs/design/world-machine-spec-2026-12-10.md (strict per-source L4, grace-buffered L3, L6 crash-never-resumes / planned-marker-once, L9 >= 2 independent original outlets with cited Choir stories counted strictly as their underlying outlets)'
    - 'No hidden dossiers on humans (all user personalization lives on the user''s computer as readable, editable text)'
    - 'Two-tier Choir Desk privacy & security fence: zero PII and zero exact live host/VM operational details in the public Choir Desk corpus; deeper anonymized traffic/ops analysis stays owner-private'
    - 'Texture desks never stop reading raw sources (raw share > 0)'
    - 'Free-tier primary with paid providers as backup only (do not expand paid spend to mask architectural waste; no arbitrary invented call limits — learned pacer only)'
    - 'P0 Live Paper Health Gate (scripts/check-live-paper-health) after every deploy and past minute 7/10'
    - 'Adversarial drills run on d@e only, never on the paper or owner''s computer'
    - 'Every doc and spec lives in the repository (zero out-of-repo design drift)'
    - 'Honest reporting: never claim done without running and observing the check pass'
  excluded:
    - Expanding paid model token spend to buy throughput before four-stroke architectural efficiency is proved
    - Building a second competing capture router or a separate analytics database outside the existing commitment/hypergraph tape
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
  - id: WM9
    name: Paper VM SQLite stability, write-through SnapshotCache, and Event Layer recall (Slices 1a, 1b, 2)
    scope: Eliminate SQLite scan storms (indexed trajectory run lookups, write-gen story-index cache, WAL read pool max_open=12, detached 90s write-through SnapshotCache, skip idle surprise routing); upgrade event_layer.go with strict Law L9 PublisherKey, unmapped nearest-neighbor peer lead recall in the same Jev call (2,000-char fail-closed read), read-only shadow router, and single-batch wm_bundle RecordEgressRead (6x fewer WM commits).
    class: orange
    review: one seat
    depends_on: [WM5, WM6]
    carrier: origin/main b427430de (Slice 1a) + a509c9f9f / a8a9dd8f1 (train-slice1b-slice2, Main CI 50987121215, proved live on Node B)
    status: proved
  - id: WM10
    name: Four-Stroke Capture Router, 1-Source Host Search, Corpus-First Texture & LearningRecord (Slice 3)
    scope: 'Make every intelligence-spending decision a calibrated forecast before expenditure. Unify Law L9 provenance across admission and story_publish.go; wire Store B capture_ready.go; turn capture_router.go into the sole deterministic router with pooled Beta posteriors (p0, ps, pm, pd, pp) and uplift-ranked crash-safe loop-proof 1-source host corroboration search (0 LLM); draft Texture corpus-first from EvidencePacket and gate Research casts on explicit unresolved-gap forecasts; isolate texture: in its own dispatcher lane; restore RecordNewsroomGroundForecast; emit append-only LearningRecord over existing commitment records; cut capture_arrival.go over off legacy management_task intake and drain queued tasks via SupersedeLegacyIntakeTasks.'
    class: red
    review: two seats
    depends_on: [WM9]
    carrier: 'origin/main bcca62ac9, boot fix d0ae2c171; deployed'
    status: landed
  - id: WM11
    name: Delete competing legacy capture and intake routers (Slice 4)
    scope: After WM10 soaks live and proves 0 legacy management_task intake runs, delete intake_labels.go, intake_job.go, intake_shadow.go, intake_overrides.go, arrival_task.go, management_opening_page.go, management_candidates.go, and intake-specific management_tasks branches while preserving cold-replay decoders.
    class: orange
    review: one seat
    depends_on: [WM10]
    carrier: planned
    status: pending
  - id: WM12
    name: Pre-Jev webxtract extraction, closed-loop polling/routing adaptation & two-tier Choir Desk (Slices 5 / 5b)
    scope: Port MIT taehnkim/webxtract (tiny.bin, pure no-cgo Go html2+, -48% boilerplate) upstream of Store B vectors, BM25, entitytext, and event_layer; associate programmatic Store B real-image candidate collections (visible in Sources, fallback hero, Research/Texture editorial authority); wire deterministic ProduceBeatIndexAt + v2 story Textures; close the loop on source_schedule.go hazard-weighted cadence T_s* = sqrt(2c/(w*mu)) and free-provider cache-locality routing from settled LearningRecords; expose the two-tier Choir Desk projection (public k-anonymized vs owner-private ops/traffic analysis).
    class: orange
    review: one seat
    depends_on: [WM10, WM11]
    carrier: 'Slice A 78d8d7bd1 and Slice A2 03bb7ec31 live on origin/main; the rest planned'
    status: working
decisions_for_the_owner: []
owner_rulings:
  - on: 2026-12-22
    decision: Refocus K9 World Machine mission on 10-16x throughput via production quality efficiency, One Optimal System, free-tier primary token discipline, and two-tier Choir Desk visibility
    said: '"we should revise the wm learning engine mission doc now that we realize our objective is 10-16x throughput by improving production quality efficiency"; "we need to optimize our throughput alongside content quality. yes, we need to document and report on all the choir data in the choir desk, and then that will self-optimize. but until we get there, how do we do this right now? we can 10x our throughput while improving our learning potentials. the answer is in refocusing on four stroke learning engine in this architecting process."; "The overlapping half built systems need to GO! One optimal system replaces it."; "I don''t want to expand spend rn. Let''s stay with paid as backup for now."; "i want to be as open as possible but not create vulnerabilities and expose people''s safety. so no pii. cant give exact information on live system operations."'
    read_as: 'Elevate K9''s operational north star to 10-16x distinct, independently supported (Law L9), materially useful publications/hour (~20/hr from ~2/hr baseline) at unchanged free-tier-primary spend (~22 calls/pub vs ~363 observed on 2026-12-22 05:30-06:00Z, where 78.3% of inference burned on Research and management_task triage while event flushes yielded 0 new corroborations). Execute Phase 4 (WM9-WM12) on the unified hypergraph + commitment tape with zero overlapping routers, emitting append-only LearningRecords so the two-tier Choir Desk (public k-anonymized vs owner-private anonymized traffic/ops analysis) inherits causal non-Goodhartable data from Day 1.'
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
  slice: 'Phase 4 (10-16x production efficiency), 2026-12-22 17:09Z. LIVE on origin/main d0ae2c171: WM9; WM10 + TE1 bcca62ac9 (single capture_router.go) with boot fix d0ae2c171 (wm_newsroom_bootstrap from more than 10 minutes to 10ms); WM12 Slice A 78d8d7bd1 and A2 03bb7ec31 (4 to 5 of 30 front stories with a real File photo); prominence 22/30. 0 legacy management_task intake runs and 0 capture-batch timeouts (lead console readings). 7-day lane-CI Brier clock on d@e scores after 2026-12-24T04:02:10Z.'
  source_ref: origin/main d0ae2c171
  deploy_identity: 'staging and Paper VM d0ae2c171aad; scripts/check-live-paper-health OK 17:10Z with persistent_disk 87.9% warning.'
  candidate:
    id: none
    state: none
    ref: none
    base: none
    digest: none
    scope: []
  conjecture:
    id: WM-2
    calibration_claim: 20261222T0608Z-train-slice1b-slice2-clears-snapshot-timeouts-and-raises-recall
    claim: Deploying WM9 (a8a9dd8f1) eliminates repeated 15s SnapshotCache load timeouts and raises live corroborated event recall, setting up WM10-WM12 to achieve 10-16x distinct, independently supported (Law L9) publications/hour at unchanged free-tier-primary spend (~22 calls/pub vs ~363/pub observed 2026-12-22 05:30-06:00Z). WM-1 (20261216T0746Z, lane-CI Brier >= 0.02 over 7 days) also remains active until 2026-12-24T04:02:10Z.
    test: Live scripts/check-live-paper-health + console shadow-router counts past minute 10 on a8a9dd8f1, followed by WM10 d@e replay drill and live full-cycle throughput/quality/Brier scorecard; plus scripts/prove-wm3-lane-ci on Dec 24.
    edge: independence
    delta_o: Count distinct material Law L9 publications (never story splits or minor republishes), settle quiet/parked non-actions, separate natural vs search-discovered corroboration, and score strictly chronological first CI runs.
    scope_if_supported: Autopaper production efficiency & world-machine operational allocation under free-tier-primary token budgets, plus operational software CI forecasting.
    status: active
    evidence_refs:
      - docs/evidence/four-stroke-tla-verification-2026-12-10.md
  decision:
    what: Execute the unified four-stroke world-machine learning engine across Phases 0-4 (WM0-WM8 landed/proved -> WM9 live -> WM10-WM12 One-System 10-16x Four-Stroke consolidation) so every intelligence-spending action is a precommitted forecast over one hypergraph + commitment tape with zero overlapping routers and unchanged paid spend.
    kind: architecture
    status: settled
    evidence_ref: docs/design/world-machine-spec-2026-12-10.md
    owner_ratification_ref: owner ratifications 2026-12-16 (691933046) and 2026-12-22 (10-16x throughput via production quality efficiency, One Optimal System, free-tier primary, two-tier Choir Desk)
  belief:
    believed_state: 'WM0, WM1, WM4, WM9 proved; WM2, WM3, WM5-WM8 landed with recorded live gaps. WM10 is landed and deployed and is the live intake path; its LearningRecord and route counts have not been read. WM12 Slices A and A2 serve a few real photos.'
    main_uncertainty: 'Whether improved peer recall, targeted 1-source host search and natural arrivals sustain ~25 distinct, material, Law L9-qualified opportunities/hour; whether WM10 holds over a longer soak; whether the 7-day lane-CI clock hits n >= 30 and >= 0.02 Brier improvement on Dec 24.'
    next_observation: 'Live CaptureRoute and LearningRecord counts after a soak; the Dec 24 WM3 lane-CI evaluation.'
  blocker_or_risk: 'Capture Router stalled for over an hour. Disk usage reached 88.72%. Duplicate openings and minor revisions distort output counts. The earlier drill failure remains in docs/problems/k9-dae-staging-drills-hit-stale-selfdev-ops-and-notebook-edit-refusal-2026-12-17.md.'
  next_action: 'Restore live flushes first. Check story membership, queue drops and durable lessons before retiring legacy intake. Score the lane experiment after 2026-12-24T04:02:10Z.'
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
  - id: WM9
    boundary: deploy
    identity: 'origin/main b427430de (Slice 1a) + a509c9f9f / a8a9dd8f1 (train-slice1b-slice2)'
    proof_refs:
      - docs/changes/2026-12-21-paper-trajectory-run-lookup-and-story-index-cache.md
      - docs/changes/2026-12-21-wm-snapshot-detached-load-and-writethrough.md
      - docs/changes/2026-12-21-event-layer-recall-l9-shadow-router-and-wm-bundle-batch.md
      - docs/calibration/claims/20261222T0608Z-train-slice1b-slice2-clears-snapshot-timeouts-and-raises-recall.md
    rollback_ref: revert a8a9dd8f1, a509c9f9f and b427430de
    disposition: 'proved — Seat 2 CLEAR on b427430de (Main CI 50978750578), Seat 1 rev2 CLEAR on a509c9f9f, Seat 2 rev2 CLEAR on a8a9dd8f1, Lane CI 50983925134 + Main CI 50987121215 green (Node B + Node A); minute-13 live proof on Node B settled claim 20261222T0608Z true (brier 0.0900): 0 load worldmachine scope timeouts since boot, 0 read-pool waits, HTTP 200 status=ready, 0 OOM kills, RSS 2.14 GiB, fresh 12-source publish at 06:30:55Z, and live shadow-router corroborated events (ev-a613928c44484e45d811 total_origins=4).'
---

# The world machine: unified four-stroke learning engine (K9)

Standing: governing | kind: decided | settled-by: owner ratification 2026-12-16 (origin/main 691933046) and 2026-12-22 10-16x production-quality-efficiency refocus

Active mission **K9** of [the campaign](choir-campaign.md), superseding
[K8 (learning and trust)](../archive/definitions/choir-learning-trust-2026-12-08.md) while keeping
K8's landed foundations (`G7` rectified in [docs/learning-engine.md](../learning-engine.md),
`G10` slice 1 in `internal/messagekinds`, and `G2a`/`G1` step 1b in `7a04185c2`).

Run with `/goal docs/definitions/choir-world-machine-learning-engine-2026-12-16.md`.
History of state transitions goes in
[choir-world-machine-learning-engine-2026-12-16.ledger.md](choir-world-machine-learning-engine-2026-12-16.ledger.md).

## Core Objective (Updated 2026-12-22): 10–16× Throughput via Production Quality Efficiency

**Make the decision to spend intelligence a forecast.** Live measurement on
Node B (`2026-12-22 05:30–06:00 UTC`) established that existing free-tier model
pools already provide **~16.5× inference headroom** (`363` successful calls /
`12.62M` input tokens / `62.7%` cache reads per 30 min), yet **78.3% of calls**
burned outside Texture (`56.1%` in runaway Research sessions, `22.2%` in
generative `management_task` capture triage) while event flushes yielded `0`
newly corroborated events and `1` published revision.

By centering the **Four-Stroke Learning Engine** (`Forecast → Outcome → Lesson →
Trust`) at every allocation boundary — estimating expected incremental editorial
quality + information gain minus resource cost before the first generative
model call:

$$V(a,x) = \mathbb{E}[\Delta Q \mid a,x] + \beta\, I(Y;\theta \mid a,x) - \sum_r \lambda_r\,\mathbb{E}[C_r \mid a,x]$$

Autopaper targets **~20 distinct, independently supported (Law L9), materially
useful publications/hour** (`10–16×` over the `~2/hr` baseline at `~22` calls
per publication instead of `~363`) with **zero expansion of paid model spend**
and continuously improving Brier calibration.

## One event can have many sources (December 22)

The Hokkaido earthquake appeared as `pub-4439a4d7d` and `pub-e689cfab3`.
The copies on `ny1.com` and `abcnews.go.com` reprinted the same Associated
Press wire story. Two domains supplied one origin. The investigation also
found 106 versions of the Eisenkot story and 84 of the Serbia story. Audit
what changed between versions before treating those counts as output.

Use three units, **capture → event → story**. A capture records what one
source said. An event groups evidence about an occurrence. A story is the
editorial account readers follow as the facts develop.

1. Texture owns one membership index. Update it when opening a story,
   feeding it new evidence or adding a Research citation. Include candidate
   stories in the existing judge call so it can choose an existing account.
2. In `planStoryOpenings`, claim admission atomically so concurrent plans
   cannot open the same story twice. After the live routing proof, remove
   the legacy Management intake path and its stale instructions in
   `rlm_management_runtime.yaml` and `inbox_records.go`. Preserve replay.
3. Apply a reversible merge to the Hokkaido pair first. Keep both public
   identifiers resolvable, preserve revisions and source attribution, and
   verify that undo restores the two histories. This is the acceptance case
   for the proposed merge. No live merge receipt is recorded here.
4. Attach minor sources quietly. Only a material change to what readers
   know should move the story back up the front page.

## Investment through the same four strokes

December 29 direction for future work. Follow the [investment example](../learning-engine.md#autocapital).
Preserve the distinction between the desk that backed an investigation,
the desk that performed it and the evidence that settled it. Trace the
subsequent allocation back to both judgments. Reuse the precommitment
protocol across computers, with each custodian enforcing its own grants.
Read-only replay should let us compare allocation choices before any
change in live authority. This adds no production capability.

## What the four desks should learn together

When [K24](choir-exact-textures-cutover-and-markdown-deprecation-2026-12-22.md)
reaches the live Autopaper Texture desk, design the cutover and desk learning
together. Compare full news cycles against the same 10–16× target and spend.
Trace tokens per story, compile and reducer failure rates, and revisions per
story to distinct useful publications per hour. Check what readers see and
Autoradio speaks. Feed failed attempts back into the next forecast and keep
`scripts/check-live-paper-health` green throughout.

The owner kept desk learning active on December 22. Judge it alongside the
10–16× throughput goal. Compare distinct, independently supported stories
per hour, duplicate openings, material updates, dropped work and forecast
accuracy over comparable news cycles. Keep the same corroboration standard.

- **Capture and Management.** In 20 minutes the 64-slot World Machine
  capture queue dropped 191 scoring jobs and 95 ingest jobs. Keep corpus
  reads from non-Texture `management_task` work out of that queue. Measure
  drops and completed flushes again under comparable load.
- **All four desks.** Record `reduce_refused` and the class of each desk
  cell failure durably on the tape. Today only Engineering receives the
  calibration digest and no Paper desk has `world.view`. Give each desk
  a narrow read-only view of relevant forecasts, outcomes and failure
  lessons through its custodian. Check that a later turn can use a lesson
  after restart without gaining wider access.
- **Research and Texture.** Replace the fixed `0.5` gap forecast with a
  calibrated estimate of the chance that research will resolve the missing
  fact. Weigh the likely editorial gain against cost and delay before
  searching. Compare the prediction with the evidence Texture actually
  used, including cases where waiting was the better choice.

## Execution cadence

1. **Phase 0 (`WM0`, proved):** Formal TLC2 proof (`L4` strict per-source, `L3` grace-buffered settlement, exhaustive supersession) and SPINE.v3 retirement.
2. **Phase 1 (`WM1`–`WM3`, proved/landed):** Unified hypergraph & four-stroke storage primitive, REPL four-stroke bundling, and live Choir lane-CI beat + Methods desk (7-day Brier clock armed on `d@e`, scores after `2026-12-24T04:02:10Z`).
3. **Phase 2 (`WM4`–`WM6`, proved/landed):** Capture local-region compression + Texture raw-text scoring (`WM4` proved on `d@e`), hierarchical Autopaper newsroom tree (`front → beats/offbeats → story`), multi-horizon prominence, Choir self-citation/transclusion, and Law L9 underlying-outlet gate.
4. **Phase 3 (`WM7`–`WM8`, landed):** Calibrated capture-trust raw-read dialing (strictly `> 0` floor), corpus reputation, learned carry/exercise, and personal-computer explicit-publish + opt-in anonymous aggregate statistics boundary.
5. **Phase 4 (`WM9`–`WM12`, active — 10–16× One-System Production-Efficiency Consolidation):**
   - **`WM9` (Live on `a8a9dd8f1`):** SQLite scan-storm elimination (`b427430de`, `a509c9f9f`) + `event_layer.go` strict L9, unmapped peer lead recall, shadow router, and 1-batch `wm_bundle` (`a8a9dd8f1`).
   - **`WM10` (Live on `bcca62ac9`, boot fix `d0ae2c171` — Slice 3, RED):** Single Four-Stroke `capture_router.go` (`CaptureDecision` + `EvidencePacket` forecast-before-spend), uplift-ranked crash-safe loop-proof 1-source host corroboration search (`0` LLM), corpus-first Texture + explicit-gap Research forecast, dedicated `texture:` dispatcher lane, restored `RecordNewsroomGroundForecast`, append-only `LearningRecord` over existing commitment records, and `capture_arrival.go` cutover + `SupersedeLegacyIntakeTasks` drain.
   - **`WM11` (Slice 4):** Delete competing legacy capture/intake routers (`intake_labels`, `intake_job`, `arrival_task`, intake `management_tasks`) while preserving replay decoders.
   - **`WM12` (Slices 5 / 5b):** Pure-Go `webxtract` (`html2+`) upstream of Store B vectors/BM25/`entitytext`/`event_layer`; Store B programmatic multi-image candidate collection (Sources + fallback hero); deterministic `ProduceBeatIndexAt` + v2 story Textures; closed-loop source-polling ($T_s^*$) & free-pool cache-locality adaptation; and the two-tier Choir Desk Exact Texture projection (public k-anonymized vs owner-private anonymized traffic/ops analysis).
