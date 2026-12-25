---
definition_version: 7
readiness: executable
authority: 'Owner direction of 2026-12-25 quoted below: vision for research and texture RLMs, deeper voice/podcast density toward 50% of radio airtime, many and rotating voices, takes as Exact Textures, symbolic-program state with embedded content, and four-stroke adaptive prediction of images and podcasts.'
review:
  reviewer: none
  frozen_ref: none
  verdict: none
  evidence_ref: none
start:
  captured_at: 2026-12-25T11:45Z
  source:
    canonical_ref: origin/main b06439201
    deploy_identity: 'staging and Paper VM 32fe2e29a803; health gate OK at 11:19Z, then BROKEN again (RSS 5.21-5.39 GiB) during StartTelemetryRetirement; fixes frozen pending lane/texture-retire-streaming'
  what_is_true_now:
    - 'The 500-feed podcast pipeline has 5,580 transcripts (99.7% of 7d episodes), 1,874 clips and 0 podcast-discourse objects/articles; public clip API serves 36 clips and 3/3 Bloomberg News Now clips are dead 404s; podcast/take vector tables are deployed but 0 embedded.'
    - 'Choir provider/gateway and model catalog support image blocks and vision by default, but no research or texture RLM turn has received pixels; only management desk shots and the modelpolicy verify tool send images.'
    - 'Staging has choir.texture_doc.v4 specified (V4-0 1ce63e5ec) and V4-1 code in two-seat RED review; Choir Desk v4 conversion is the Exact Textures evaluation.'
    - 'Exact Web /exact/ runs Exact 2 with the landing embed, R1 bundle halving, R2 session dedup and Android FGS stopgap landed in b06439201 (exact-mobile-train-1); exact-web-ci and /exact/ publish wait behind P0. Exact 3 is a separate disjoint rewrite for Web/iOS; Android Play ships on Exact 2 first then migrates.'
    - 'The Paper throughput wave paper-train-3 is on main and deployed (32fe2e29a803) but the P0 texture retirement spike pins 2.44-3.03 GiB until lane/texture-retire-streaming lands.'
  worktrees:
    - path: .lane/trees/docs-work-plan-2026-12-25
      status: dirty
      class: goal_candidate
      owner: lead
      touch: goal_owned
      recovery: lane rm docs-work-plan-2026-12-25 after landing
    - path: every other lane under .lane/trees and .t3/worktrees
      status: unknown
      class: other_agent_wip
      owner: respective lane owners
      touch: forbidden
      recovery: leave in place
finish:
  deliver: Research and texture RLMs see images, every voice artifact (podcast episode, clip, user take, spoken answer) flows through one capture-transcribe-embed-discourse-Texture-clipping-airing pipeline, about half of Autoradio airtime is podcast/voice content with naturally rotating voices, and the four-stroke learning engine forecasts and settles image and podcast choices adaptively.
  artifact: Live choir.ViewImage runs and image_fit/discourse_priority forecast-and-settlement records; podcast/take discourse objects and Textures with citations and cross-podcast/world-event links; live Autopaper story images rendered uncropped with related-story thumbnails and 2+ pictures where useful; Autoradio programme telemetry measuring podcast share and voice rotation.
  acceptance:
    - action: On staging run a research or texture cell that calls choir.ViewImage on a rights-cleared candidate set and then chooses, refuses or embeds a picture.
      proves: The RLM received real image pixels in its turn and its decision used them; no private or non-eligible image leaks into a public sink.
      evidence_class: Deployed run ledger, image blocks in run memory, accepted revision/refusal receipt
    - action: Run scripts/status-podcast-discourse and fetch public Autopaper stories and Autoradio programme telemetry after PD-2 and V-Host-1b deployments.
      proves: Podcast discourse objects and articles are non-zero and rising, cross-podcast and world-event edges exist, podcast/take vectors are populated, and the aired podcast share is measured against the 50% target with multiple voices rotating.
      evidence_class: Node B graph counts, published Texture IDs, live programme/airtime telemetry
    - action: Open a published story and Texture on web, iOS and Android and play the Autoradio segment over the same images.
      proves: Editorial photos are uncropped, the hero overlaps upward on the web reader, multiple pictures and related-story thumbnails render, and audio/visual layout holds on the devices.
      evidence_class: Deployed browser screenshots and device playback checks
    - action: Inspect forecast and settlement records for image_fit and discourse_priority across one full news cycle.
      proves: Forecasts precede actions with probabilities, outcomes are external or world-derived, lessons feed the next queue/image choice, and personalization lives only in user-readable files.
      evidence_class: Live calibration records and settlement receipts
    - action: Run scripts/check-live-paper-health before and after each wave and deploy.
      proves: Every required check exits zero; a P0 stops feature work until the Paper is profiled, repaired and healthy.
      evidence_class: Timestamped health checks tied to deployed commits
  rollback: Revert the affected station and redeploy the last compatible writer/reader; restore the prior prompt and feed/queue weights if a forecast change regresses airtime or throughput; never delete published Textures or transcripts.
  landing:
    required: true
    environment: staging
    required_receipts: [pushed_commit, ci, deploy, environment_identity, deployed_acceptance]
value:
  better_means: More of what Autoradio airs is current, varied, cited voice content with accurate, uncropped, well-chosen real pictures; the desks spend their transcription, analysis and image inspection on what listeners and readers actually use, and learn from the difference.
  goodharting_would_be: Counting an empty podcast mention as discourse, counting a dead or repeating clip as podcast airtime, sending images that are never inspected, inflating coverage with unapproved AI pictures, or forecasting without external settlement.
homotopy:
  realism_axis: Start from one podcast episode and one image candidate observed, understood and settled; then scale to all feeds, all takes, multiple pictures and multi-voice programming while keeping the same handles, custody and forecast records.
boundaries:
  mutation_class: red
  authority_sources:
    - Owner direction of 2026-12-25 quoted below
    - AGENTS.md, docs/choir-doctrine.md and docs/computer-ontology.md
    - docs/design/choir-work-plan-2026-12-25.md and docs/definitions/choir-campaign.md
    - docs/learning-engine.md for the four-stroke rules
  must_preserve:
    - One Voice/Texture pipeline and existing corpus-native handles and zero duplicate web captures; one Texture custodian, scoped leases and precommitment records between desks.
    - No switches, no model-call quotas, no hidden dossiers; personalization lives only in the user's readable editable files; rights-cleared or owner-scoped images only, no automatic AI story illustrations.
    - Every intelligence-spending action with a forecast settles against an outcome the author cannot write; self-scores are never sole authority; trust attaches to desks, not model families.
    - Keep Resource efficiency on-device first; measure RSS/alloc/bundle/airtime; run scripts/check-live-paper-health before and after deploys; do not deploy past a broken Paper.
    - Preserve append-only tape, revision identity and publication history; reverting changes never retracts a publication.
  excluded: [Deleting published transcripts, Textures or takes; hidden profiling of people; unapproved spending; automatic AI illustrations; switching away from Exact in this wave]
  protected_surfaces: [Texture canonical writes and publication, desk grants and run acceptance, tape and replay, image corpus rights and provenance, public/private disclosure gates, model-call and provider boundaries]
stations:
  - id: V1
    name: Give research and texture RLMs eyes
    scope: >-
      Land VIS-1 choir.ViewImage and the corpusd image view endpoint with
      rights-clean candidate sets (1-6, non-AI CC0/CC-BY/source-licensed),
      generalized image injection, deskprotocol 27.0.0, prompt updates to
      inspect candidates before hero/figure/refusal; then VIS-2 image_fit
      forecast/settlement records and uncropped/overlapping multi-picture
      rendering across web, Exact and Autoradio.
    class: red
    review: two seats
    depends_on: []
    carrier: lane/rlm-image-input
    status: working
  - id: V2
    name: Podcast density, transcription scale and rotating voices
    scope: >-
      Grow verified feeds from 500 toward 2,000+, add tiered polling and a
      predicted-value priority transcription queue, ship V-Host-1b semantic
      clipping and dead-clip pruning/liveness, fix client clip relocation,
      raise programme clip caps toward 50% airtime, and ship natural multi-voice
      DJ rotation across mesm and native voices.
    class: orange
    review: one seat
    depends_on: []
    carrier: none
    status: working
  - id: V3
    name: Every podcast as discourse and a Texture
    scope: >-
      PD-0 coverage status, PD-1 idempotent podcast discourse objects and
      cross-podcast/world-event edges with discourse_priority forecasts,
      PD-2 every-podcast discourse Textures with citations, clips,
      transclusion, multi-speaker attribution and 2+ rights-checked pictures,
      PD-3 feed discourse and clips into world-event story research.
    class: red
    review: two seats
    depends_on: [V1]
    carrier: lane/podcast-discourse-baseline
    status: working
  - id: V4
    name: Takes and spoken answers as Textures in the same pipeline
    scope: >-
      Put user takes and spoken answers through the same transcribe, embed,
      discourse, Texture and playback pipeline as podcasts: responds_to links,
      transcription/word timing, voice rotation playback, citations and
      transclusion, and outcome-settled surfacing.
    class: red
    review: two seats
    depends_on: [V3]
    carrier: none
    status: pending
  - id: V5
    name: Adaptive prioritization through the four-stroke learning engine
    scope: >-
      Forecast expected value before transcribing/analyzing/clipping/airing
      podcast and take candidates and before choosing images; settle from
      airing/listen/skip/completion, citations and engagement; feed lessons
      into feed weights, queue priority, image priors and prompts with
      calibration scorecards and trustworthy desk attribution.
    class: orange
    review: one seat
    depends_on: [V1, V2, V3]
    carrier: none
    status: pending
decisions_for_the_owner:
  - id: D1
    question: Which model provider budget may image inspection and discourse extraction spend on?
    why: Images and per-episode extraction add model calls and cost.
    options: [Free-tier pools first with paid fallback, paid vision model for all inspections]
    default: Free-tier image-capable pool first with existing paid fallback; no new spending authority, measure cost per accepted choice.
owner_rulings:
  - on: 2026-12-25
    decision: Vision for the research and texture RLMs
    said: "ahhh, this is major. we have a whole world ahead of us. our models dont have vision yet!!! we did everything thus far with blind models. ... all of our models in use support images we just havent been using them in rlms have we"
    read_as: Enable image input for research and texture desks through the existing image-capable models and gateway; treat vision as a core perception modality, including image selection, verification and multi-picture Textures.
  - on: 2026-12-25
    decision: Podcast density, voices and discourse
    said: "we need more podcast density. more podcast frequency. more voice content. more voices. never was it meant to be a single voice. even the ai dj voice should rotate. thats only natural. anyway, the key thing is that it seems that podcasts are getting skipped ... we should be aiming for 50% of radio time to be podcast time. maybe we need to increase our podcast capture/transcription. or processing into the object graph... we should be having textures write articles on every podcast, of course. of treating them as a discourse, connecting them on shared content and interlinking their topics with world events. obviously."
    read_as: Target about half of Autoradio airtime as podcast/voice content; scale capture, transcription, clipping and discourse Textures; connect podcasts as a discourse and to world events; rotate voices including the AI DJ.
  - on: 2026-12-25
    decision: Systematic podcast/transcription/clipping scale and learning-engine integration
    said: "we need to add many podcasts and increase our throughput of transcribing and clipping. how should we go about this systematically? how do we integrate the learning engine in this? we should be predicting what images to include, what podcasts to listen to and analyze, adaptively."
    read_as: Build one unified voice pipeline, scale feeds/transcription/clipping through a value-ranked queue, and have the four-stroke engine forecast and settle what images to include and what podcasts/takes to analyze and air.
  - on: 2026-12-25
    decision: Editorial pictures uncropped, overlapping, multiple, and shown with related stories
    said: "images extend above, overlapping with the text and metadata above them. currently we are cropping pictures oddly. also, do we ever get multiple pictures per texture? and we should display pictures with related stories if they have pictures ... similar for autoradio. cant crop the photo."
    read_as: Remove fixed cover crops for story/editorial photos in web/Exact/Autoradio/iOS artwork; allow upward overlap with title/metadata; support multiple pictures per Texture and related-story pictures.
  - on: 2026-12-25
    decision: Symbolic program state with embedded content, and doubling down on Exact
    said: "basically, it occurs to me important that the system be symbolically code. the state is a computer program. and you embed the content inside of it. rather than having a chat type that has code embedded inside it. or in other words, the message list of a single agent isnt the user experience model ... openai's version locks in a chat interface model, while chat is the thing to transcend."
    read_as: Durable state is a typed symbolic program/Texture with content embedded; chat/voice are inputs; keep domain logic in shared portable contracts while doubling down on Exact (Android on Exact 2 first, then migrate to Exact 3).
now:
  status: working
  slice: 'P0 recovery first; V1/V2/V3 in lanes and RED review; promotion of the 2026-12-25 work plan and campaign sync in docs-work-plan-2026-12-25.'
  source_ref: origin/main b06439201
  deploy_identity: 'staging and Paper VM 32fe2e29a803 (health gate BROKEN during texture retirement spike; fixes frozen until lane/texture-retire-streaming lands)'
  candidate:
    id: none
    state: none
    ref: none
    base: none
    digest: none
    scope: []
  conjecture:
    id: K25-vision-voice-density
    calibration_claim: 20261225T1145Z-vision-and-podcast-density-wave
    claim: Giving research/texture RLMs image input and routing podcast/take voice through one discourse-and-Texture pipeline with four-stroke prioritization will raise measured podcast airtime share toward 50% with rotating voices, and improve image choice and discourse coverage over the 2026-12-25 baseline without hurting Paper throughput.
    test: Compare against the 2026-12-25 baseline (0 discourse objects, 0 podcast articles, 36 public clips, no RLM image blocks) with status-podcast-discourse counts, run ledgers, programme/airtime telemetry and Paper distinct stories/hour after the V1-V5 deployments.
    edge: missing_oracle
    delta_o: Require real aired/listened/cited outcomes and visual verifier or independent reader judgments, not desk self-scores alone.
    scope_if_supported: The measured staging podcast/take/image programme and the feeds, shows and candidates in its settled cycles; no claim of universal model capability.
    status: active
    evidence_refs: []
  decision:
    what: Execute vision, voice/podcast density and adaptive prioritization as K25 in parallel with P0 recovery and Exact Textures v4; land only through green CI, deploy and health gate.
    kind: operational
    status: settled
    evidence_ref: owner rulings above
    owner_ratification_ref: Owner direction of 2026-12-25
  belief:
    believed_state: The substrate for vision and vectors exists and the podcast transcript base is nearly complete for 500 feeds, but no RLM has seen an image, no podcast discourse object exists, and podcast airtime share is far below 50% while Paper recovery is the immediate gate.
    main_uncertainty: Whether image-aware desk choices and value-ranked podcast prioritization actually improve listen/citation outcomes and airtime share without adding model cost or Paper load.
    next_observation: The first live choir.ViewImage run with image blocks in memory, the first published podcast-discourse Texture, and measured podcast share/voice rotation plus forecast settlements after deploy.
  blocker_or_risk: Live Paper P0 (retirement spike OOM) blocks all landings; image inspection and per-episode extraction add model calls; podcast/take vectors are empty until backfill; Play Console/$25 remains owner-side.
  next_action: Land lane/texture-retire-streaming for P0 recovery; keep V1/V2/V3 lanes moving; after recovery land queued Exact Web and host-only lanes and this docs plan, then promote V4-1/VIS-1/PD-1.
receipts: []
---

# K25. Vision, voice density and adaptive discourse

Standing: governing | kind: wanted | settled-by: owner direction of 2026-12-25

This station turns the 2026-12-25 owner direction into executable stations:
the research and texture RLMs gain vision; podcast episodes, clips, takes and
spoken answers share one pipeline and become discourse Textures; Autoradio
targets about half of airtime as podcast/voice content with rotating voices;
and the four-stroke engine predicts and settles image and podcast choices.

The working plan is [choir-work-plan-2026-12-25.md](../design/choir-work-plan-2026-12-25.md).
The Exact Textures schema and Choir Desk evaluation are
[texture-doc-v4-visualizations-2026-12-25.md](../design/texture-doc-v4-visualizations-2026-12-25.md)
(K24), and the learning theory is [learning-engine.md](../learning-engine.md)
(K9). The podcast discourse baseline lives in lane
`podcast-discourse-baseline` (`scripts/status-podcast-discourse` +
`docs/design/podcast-discourse-object-graph-2026-12-25.md`) until that lane
lands.
