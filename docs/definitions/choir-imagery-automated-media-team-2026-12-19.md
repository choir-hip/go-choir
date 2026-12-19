---
definition_version: 7
readiness: executable
authority: 'owner roadmap ruling 2026-12-19: product sequence item 5 — recording, publishing and distributing takes unified into the Automated Media Team / Metaplatform; item 7 — rights-clean Image Corpus + on-demand generation serving Texture, Autoradio, Dynamic Island, and Social; item 9 — marketing launch powered by the Choir automated media team, also offered as a flagship paid product: "let Choir automate your own media team!"'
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
    - 'Takes, comms, and multi-platform distribution are not unified into one Automated Media Team / Metaplatform desk; the automated comms function of 2026-12-06 is not built as this track.'
    - 'No rights-clean image corpus or on-demand generation service populates Texture, Autoradio, Build 12 Dynamic Island, and Social.'
    - 'Listening to news alone does not inspire people to record takes; Choir is not yet a metaplatform distributing takes across X, Bluesky, LinkedIn, audiograms, and newsletters.'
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
  deliver: 'Choir has a rights-clean image corpus plus on-demand generation serving Texture, Autoradio, Build 12 Dynamic Island, and Social, and a unified Automated Media Team / Metaplatform desk that records and distributes takes across channels behind supervised approval, with engagement metrics feeding back into K9.'
  artifact: 'Rights-clean image corpus with stored credit/rights and on-demand generation service; image attachment refs across Texture, Autoradio, Build 12 Dynamic Island, and Social; unified Takes + Comms multi-platform distribution desk (X, Bluesky, LinkedIn, audiograms, newsletters) behind supervised approval; engagement metrics feedback into K9; deployed proofs and change log entries.'
  acceptance:
    - action: build and prove the rights-clean image corpus and on-demand generation service, then render attached images in Texture, Autoradio, Build 12 Dynamic Island, and Social
      proves: rights-clean found/generated images populate all four surfaces through one attachment contract
      evidence_class: CI + exact/generation tests + staging/device proof
    - action: run a take from recording through unified Takes + Comms to approval and distribution on X, Bluesky, LinkedIn, audiograms, and newsletters, verifying no channel post ships without supervised approval
      proves: recording, publishing, and distribution are unified behind supervised approval across channels
      evidence_class: deployed proof on staging + channel dry-run/live receipts + audit trail
    - action: feed real engagement metrics from distributed takes/posts back into K9 forecasts/lessons and prove subsequent recommendations change
      proves: engagement metrics close the loop into K9 without hidden listener dossiers
      evidence_class: deployed proof on staging + replayable forecast/engagement count
  rollback: 'Docs registration reverts by reverting this commit. Each implementation station lands independently with review and CI and reverts cleanly by git revert; approved/distributed channel posts are external and are not deleted by code revert, so channel disconnects and audit records stay intact.'
  landing:
    required: true
    environment: staging
    required_receipts: [pushed_commit, ci, deploy, environment_identity, deployed_acceptance]
value:
  better_means: 'A listener has a visual and media companion at every surface, and recording a take flows into supervised multi-platform distribution that turns Choir into a metaplatform and key distribution channel, with real engagement teaching K9.'
  goodharting_would_be: 'Using images without stored rights/credit; posting to channels without supervised approval; counting drafts as distribution; faking engagement or hiding how it feeds K9; or hardcoding channel adapters instead of one unified Takes + Comms desk.'
homotopy:
  realism_axis: 'Rights-clean image corpus + on-demand generation -> attachments in Texture, Autoradio, Dynamic Island, and Social -> unified Takes + Comms distribution desk behind supervised approval -> engagement metrics feeding K9 and marketing powered by the Automated Media Team.'
boundaries:
  mutation_class: 'red (external social publishing, supervised approval, image rights, and K9 engagement writes; this docs station is green)'
  authority_sources:
    - 'Owner roadmap ruling 2026-12-19: items 5, 7, and 9 (Automated Media Team / Metaplatform, rights-clean Image Corpus + on-demand generation, marketing launch, flagship paid product "let Choir automate your own media team!")'
    - 'AGENTS.md (no switches, no secrets in repo, approval for irreversible/external acts, four-stroke learning)'
    - 'docs/operating-contract-rationale.md and docs/big-picture.md'
  must_preserve:
    - 'Every image records rights and credit; no rights-unclean source enters the corpus'
    - 'No channel post ships without supervised approval; approval is an owner/authorised-desk act on the tape'
    - 'No hidden listener dossiers; engagement metrics feed K9 through explicit aggregates and private readable/editable personal text'
    - 'No secrets, provider tokens, or owner email addresses in repo, docs, or output'
    - 'No switches: new behavior ships on by default; rollback is revert plus channel disconnect/takedown'
  excluded:
    - 'Android parity (on hold until marketing readiness)'
    - 'Exact 3 cutover/Simplex/local voice (K13), Autoradio desk learning (K14), and sparse beats/sandbox reporter (K15)'
  protected_surfaces:
    - 'External social/comms publication paths and supervised approval boundary'
    - 'Image corpus rights/credit records and generation provider calls'
    - 'K9 hypergraph forecast/outcome/lesson store'
    - 'Take recording/publishing storage and permalinks'
stations:
  - id: M0
    name: Author and land K16 goal file, campaign entry, and big-picture amendment
    scope: Register K16 in docs/definitions/choir-campaign-2026-11-27.md and record the 2026-12-19 roadmap ruling, Metaplatform insight, and seams in docs/big-picture.md; pass doc/goal/entry gates.
    class: green
    review: none
    depends_on: []
    carrier: lane t3/roadmap-campaign-updates
    status: working
  - id: M1
    name: Rights-clean image corpus and on-demand generation service
    scope: Build a rights-clean image corpus with stored credit/rights and an on-demand generation service serving stills for Choir surfaces.
    class: red
    review: two seats
    depends_on: [M0]
    carrier: none yet
    status: pending
  - id: M2
    name: Image attachments across Texture, Autoradio, Build 12 Dynamic Island, and Social
    scope: Define and implement the Seam 2 Story/Segment Image Attachment contract so rights-clean found/generated images populate Texture, Autoradio, Build 12 Dynamic Island, and Social.
    class: orange
    review: one seat
    depends_on: [M1]
    carrier: none yet
    status: pending
  - id: M3
    name: Unified Takes + Comms multi-platform distribution desk behind supervised approval
    scope: Unify recording/publishing takes and comms into the Automated Media Team / Metaplatform desk; expose the Seam 3 Take & Distribution Draft API; publish to X, Bluesky, LinkedIn, audiograms, and newsletters behind supervised approval with a full audit trail.
    class: red
    review: two seats
    depends_on: [M0]
    carrier: none yet
    status: pending
  - id: M4
    name: Engagement metrics feed back into K9 and marketing launch powered by the team
    scope: Capture engagement metrics from distributed content and feed them into K9 forecasts/lessons; prove the Choir Automated Media Team powers the marketing launch and is offerable as a flagship paid product.
    class: orange
    review: one seat
    depends_on: [M2, M3]
    carrier: none yet
    status: pending
decisions_for_the_owner: []
owner_rulings:
  - on: 2026-12-19
    decision: roadmap to marketing and Track 4 Image Corpus + Automated Media Team / Metaplatform
    said: 'product sequence to marketing items 5, 7, 9: recording, publishing and distributing takes unified into the Automated Media Team / Metaplatform; rights-clean Image Corpus plus on-demand generation serving Texture, Autoradio, Dynamic Island, and Social; marketing launch powered by the Choir automated media team, also offered as a flagship paid product: "let Choir automate your own media team!"'
    read_as: 'Track 4 (K16) runs alongside K9 and K13-K15. Listening to news alone does not inspire people to record takes; automating multi-platform content publishing (X, Bluesky, LinkedIn, audiograms, newsletters) makes Choir a metaplatform and key distribution channel. Images and unified takes/distribution are decoupled via Seam 2 (Story/Segment Image Attachment) and Seam 3 (Take & Distribution Draft API), with engagement feeding K9.'
now:
  status: working
  slice: 'K16 Track 4 docs registration complete; M1-M4 pending.'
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
    id: K16-C1
    calibration_claim: none yet (the executing lane precommits its claim before the first behavior station lands)
    claim: 'A rights-clean image corpus plus one unified Takes + Comms distribution desk behind supervised approval turns listening into take recording and multi-platform distribution, and engagement feedback into K9 improves subsequent content and distribution decisions.'
    test: 'Image rights/credit audit, rendering on all four surfaces, approved multi-channel distribution receipts, and replayable engagement-to-K9 learning count.'
    edge: independence
    delta_o: 'Require real external channel receipts and approved distribution plus real engagement outcomes feeding K9, not just draft records or local mocks.'
    scope_if_supported: 'Rights-clean imagery across surfaces and a supervised multi-platform Automated Media Team / Metaplatform with engagement learning.'
    status: proposed
    evidence_refs: []
  decision:
    what: 'Execute K16 Track 4 after the 2026-12-19 owner roadmap ruling.'
    kind: architecture
    status: settled
    evidence_ref: docs/definitions/choir-campaign-2026-11-27.md
    owner_ratification_ref: owner roadmap ruling 2026-12-19
  belief:
    believed_state: 'No rights-clean image corpus/generation service, no unified Takes + Comms distribution desk, and no engagement-to-K9 loop exist as this track. Build 12 (`1.1 (507362)`, `b9c5da329`) is the TestFlight baseline.'
    main_uncertainty: 'Which image sources are rights-clean and affordable at launch; which channel APIs are available under provider terms; and whether supervised approval keeps external publishing safe and timely.'
    next_observation: 'Audit current image assets/rights and comms/takes code; define Seam 2 image attachment and Seam 3 draft/approval contracts; choose the first rights-clean image corpus and channel adapters.'
  blocker_or_risk: 'No blocking owner decision. External social publishing carries provider-account, credential, and irreversibility risk requiring supervised approval and red two-seat review; image generation cost and rights provenance are open risks.'
  next_action: 'Start M1 rights-clean corpus audit and M3 Takes + Comms desk design with supervised approval; define Seam 2 and Seam 3 contracts.'
receipts: []
---

# K16 — Track 4: Image Corpus, On-Demand Generation & Automated Media Team Metaplatform

Standing: governing | kind: wanted | settled-by: owner roadmap ruling 2026-12-19

Track 4 of the owner's 2026-12-19 product sequence to marketing, run in
parallel beside K9 and K13-K15.

## Metaplatform insight

Listening to news alone does not inspire people to record takes. Automating
multi-platform content publishing (X, Bluesky, LinkedIn, audiograms,
newsletters) turns Choir into a **metaplatform** and key distribution channel.
The Automated Media Team is both the engine of Choir's marketing launch and a
flagship paid product: "let Choir automate your own media team!"

## Scope and seams

- **Rights-clean image corpus + on-demand generation** serving Texture,
  Autoradio, Build 12 Dynamic Island, and Social.
- **Unified Takes + Comms + multi-platform distribution desk** behind
  supervised approval with engagement metrics feeding back into K9.
- **Seam 2 (Story/Segment Image Attachment):** stable image attachment refs
  shared by Texture stories, Autoradio segments, Build 12 Dynamic Island, and
  Social, decoupling generation from each surface.
- **Seam 3 (Take & Distribution Draft API):** draft + supervised approval API
  for a take and its channel targets (X, Bluesky, LinkedIn, audiograms,
  newsletters), decoupling recording/publishing in K13/K14 from channel
  adapters in K16.
