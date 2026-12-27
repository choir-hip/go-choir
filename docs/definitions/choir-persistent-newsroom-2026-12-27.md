---
definition_version: 7
readiness: executable
authority: Owner direction on 2026-12-27 to couple the newsroom and storage redesign in the campaign. Each protected change requires separate review.
review: {reviewer: none, frozen_ref: none, verdict: none, evidence_ref: none}
start:
  captured_at: 2026-12-27T15:19Z
  source:
    canonical_ref: origin/main 319a4568b22a8c61d46d7dbfcd44a94c9a779291
    deploy_identity: Staging and Paper 4b343dc37fdf, health OK at 15:17 UTC, no alerts or OOM kills
  what_is_true_now:
    - Batched capture routing and story revisions exist. Production beat index consumption and persistent front deliberation are unproved.
    - The December 27 diagnostic found 57 of 60 prominence values at 0.5. Four Tel Aviv publications overlapped. Earlier routing traces were unavailable.
    - K23 storage baseline work is separate. No sealed reading attributing current growth or proof of archive reader parity is attached.
  worktrees:
    - {path: ., status: clean, class: goal_candidate, owner: lead, touch: read_only, recovery: leave in place}
    - {path: .lane/trees/k27-newsroom, status: clean, class: goal_candidate, owner: lead, touch: goal_owned, recovery: remove after landing}
    - {path: all other worktrees including storage implementation, status: unknown, class: other_agent_wip, owner: other agents, touch: forbidden, recovery: leave in place}
finish:
  deliver: Autopaper learns a continuing editorial agenda across captures and publishes better editions without increasing inference per useful outcome.
  artifact: Deployed beat and front trajectories, shared investigations, event and revision lineage, ranked editions, storage contracts and reproducible comparison and restore receipts.
  acceptance:
    - action: Freeze the N0 stream and evaluate the paired arms under the protocol below.
      proves: Better coverage of consequential events and fewer duplicate openings at lower inference per correctly covered incident.
      evidence_class: hashed input manifest, blind labels, paired replay and usage ledger
    - action: Follow one prediction through match, wake, shared investigation, revision, settlement and a changed subsequent decision on staging.
      proves: Both desks retain distinct trajectories and learn across editions.
      evidence_class: linked ledger records, publication versions and deployed reader observations
    - action: Compare incremental, cold and full rebuild results at the same head and clock, then drill interruption and restore on d@e.
      proves: A bounded working set preserves authority, editorial state and historical reads across restart.
      evidence_class: K23 isolated measurement, witness comparison, fault receipts and resource profiles
    - action: Verify seven consecutive daily editions on choir.news after rollout with client parity, cost, latency, health and editorial checks below.
      proves: The improvement survives ordinary intake and reaches readers.
      evidence_class: pinned deploy, edition receipts, independent rubric, client captures and health series
  rollback: Revert consumers before producers. Retain compatible readers, prior projection and validated tail. Restore the previous edition path and verify health and references. Never erase published history or replay effects.
  landing:
    required: true
    environment: staging
    required_receipts: [pushed_commit, ci, deploy, environment_identity, deployed_acceptance, replay, restore, editorial_comparison]
value:
  better_means: More consequential developments reach readers as well sourced continuing stories with less repeated investigation and bounded recovery cost.
  goodharting_would_be: Suppress stories, merge distinct incidents, count calls while prompts grow, manufacture score variance or discard evidence to shrink the database.
homotopy:
  realism_axis: Same contracts from one recorded beat and front through held-out multi-beat replay, isolated recovery and live editions.
boundaries:
  mutation_class: red
  authority_sources: [owner direction 2026-12-27, AGENTS.md, docs/choir-doctrine.md, docs/computer-ontology.md, docs/learning-engine.md]
  must_preserve: [one custodian per kind, single Texture owner, private computer boundaries, source provenance, exact replay, P0 interrupt, existing spending authority]
  excluded: [automatic history deletion, new canonical host copy, live Paper adversarial drills, new spending grants, irreversible cutover, client rewrite]
  protected_surfaces: [tape and evidence, canonical Texture writes, route projection, acceptance, provider calls, checkpoint and restore, privacy]
  heresy_delta: None. A change of canonical home or restore scope requires a separate owner ruling.
stations:
  - {id: N0, name: Freeze editorial baseline, scope: Capture ordered evidence and blind labels with total usage, class: yellow, review: none, depends_on: [], carrier: none, status: working}
  - {id: S0, name: K23 storage contract, scope: Measure an isolated sealed copy and inventory desk readers and restore classes, class: yellow, review: none, depends_on: [], carrier: K23, status: working}
  - {id: N1, name: Persistent beat, scope: Route evidence by predictions and share investigations across continuing incidents, class: red, review: two seats, depends_on: [N0, S0], carrier: none, status: pending}
  - {id: N2, name: Front editor, scope: Maintain a trajectory and issue nominations and challenges across beats, class: red, review: two seats, depends_on: [N1], carrier: none, status: pending}
  - {id: S1, name: K23 recovery proof, scope: Prove authorized historical reads and incremental model replay for newsroom state, class: red, review: two seats, depends_on: [S0], carrier: K23, status: pending}
  - {id: N3, name: Paired decision and release, scope: Compare held-out results then prove deployed editions and learning, class: red, review: two seats, depends_on: [N2, S1], carrier: none, status: pending}
decisions_for_the_owner:
  - {id: D1, question: "May private world state change home?", why: Moving authority changes privacy and restore, options: [retain current authority, authorize a separate migration], default: Keep private state on its computer and expose only authorized derived views.}
owner_rulings:
  - on: 2026-12-27
    decision: Persistent editorial trajectories
    said: "it is important that beat desks (and front page) have their own trajectories, processing and modeling the world over time, making predictions which are effectively subscriptions to get more information from the world."
now:
  status: working
  slice: N0 and S0
  source_ref: origin/main 319a4568b2
  deploy_identity: staging and Paper 4b343dc37fdf
  candidate: {id: none, state: none, ref: none, base: none, digest: none, scope: []}
  conjecture:
    id: K27-C1
    calibration_claim: 20261227T1519Z-newsroom-shared-evidence
    claim: Persistent desks reduce redundant openings and inference per correctly covered incident without sacrificing recall or merging unrelated events.
    test: Run the first frozen held-out comparison under the protocol below.
    edge: independence
    delta_o: Blind incident labels and account for every inference in both arms.
    scope_if_supported: The frozen stream and measured beat mix only.
    status: proposed
    evidence_refs: []
  decision:
    what: Start with one beat and a front editor while K23 measures the store.
    kind: operational
    status: settled
    evidence_ref: docs/definitions/choir-campaign.md
    owner_ratification_ref: Owner direction 2026-12-27
  belief:
    believed_state: Shared investigations may replace repeated story-level reconstruction.
    main_uncertainty: Will trajectory maintenance and front deliberation consume more than they save?
    next_observation: Costed incident-to-publication baseline and reader inventory at one sealed head.
  blocker_or_risk: Missing historical traces can bias comparisons. Freeze prospective arrivals before scoring.
  next_action: Freeze N0 input and cost schema and cross-reference each reader with the K23 baseline before running either arm.
receipts: []
---

# K27 — A newsroom that learns across editions

Standing: governing | kind: decided | settled-by: owner direction 2026-12-27

A beat desk should know what changed since yesterday. The front desk should
know which developments it overlooked. Neither should need to reread every
capture to answer those questions.

## Starting evidence

The 27 December 14:50 UTC diagnostic found 57 neutral scores, two at 0.475
and one absent among 60 front rows. With 59 usable values, the half-coverage
fallback in `mobile/AutoradioLab/paper-model.ts` did not explain that sample.
`internal/agentcore/wm_bundle.go` supplies 0.5 when forecasts are omitted.
Trace declarations before assigning that cause to an individual story.
World was primary on 43 rows. Membership can overlap in
`internal/sectionlist`. Geography alone does not establish editorial priority.

Four publications covered the December 26–27 Tel Aviv protest. Two shared
a Guardian URL. Later traces show separate opens and a revision dropping
citations. Keep the earlier Jerusalem incident as a distinct control.
Audit evolving figures, incompatible claims and legitimate separate angles.
A shared URL alone cannot decide identity. Test sports reporting alongside
watch guides, cross-border stories and genuinely political sports events.

The event layer already batches arrivals. Some corroborated events go
straight to Texture without a Research cast. Inspect the live routing ledger
and `internal/agentcore/wm_beat_rlm.go` before extending either. Registered
roles and emergent beat nodes alone do not establish editorial activity.
These observations guide diagnostics and cannot score the holdout.

## Who decides and when

1. **Capture** retains attribution and matches arrivals to incident candidates
   and open predictions using existing indexes. Combine ambiguous matches in
   the fewest provider calls the real interface permits. Preserve unmatched
   evidence for discovery. One capture may inform several beats.
2. **Beat desks** maintain a trajectory per continuing domain, including
   incident links, beliefs, disputed facts, open questions and prior decisions.
   Start with Sports and the front, then add World and US for competing
   nominations. Allow sparse sub-beats to emerge, split or retire when the
   evidence supports it. A section label need not create a desk.
3. **Research** coalesces equivalent questions across desks and follows the
   combined evidence. Return one attributed result through authorized records
   to all interested desks. Reuse a sufficient answer. A new capture need
   not launch any agent. Record why a new investigation was worth its cost.
4. **Texture** owns the continuing publication. Prefer a revision on the
   existing route when evidence changes the same account. Record why a
   separate angle deserves a sibling, why an apparent duplicate is distinct,
   or why a merge is appropriate. Keep version links, contrary evidence,
   citation additions and removal reasons inspectable.
5. **Front** maintains its own trajectory over the cross-beat agenda.
   Nominations carry incident and revision identity, changes, significance,
   uncertainty, source independence, competing stories and horizon forecasts.
   Reconcile overlapping nominations once. Choose lead, placement, section
   emphasis and omissions. Challenge a beat or commission missing coverage.
   Record predictions about choices and consequential omissions. Publish a
   reproducible edition that clients can render without another inference.
   Preserve reader-specific preferences separately from editorial order.

Follow the [learning engine](../learning-engine.md). Before observing an
outcome, record the desk, subject, evidence basis, probability, horizon,
settlement rule, authorized matching criteria and intended response. Index
the outstanding question as a subscription. Matching evidence accumulates
against the same question. A contradiction, material change, unattended
deadline or likely change to the agenda can justify deliberation. Deduplicate
delivery and combine pending changes before waking. A clock tick, page view,
repeated source or unchanged nomination alone does not justify inference.

Settle against subsequent independent evidence, including negative outcomes.
Distinguish missing observation from a negative result. Link the forecast,
match, wake or deferral, intervention, cost, settlement and later policy
decision. Test whether waking changed a useful decision relative to deferral.
Audit missed events outside existing subscriptions to prevent self-confirming
coverage. Maintain subscriptions across restart, close interrupted work under
the restart contract and never repeat a completed external effect.

## Joint storage contract

**Delivery decision, 2026-12-27.** Build and review the complete storage
redesign before presenting a PR. Keep intermediate commits and CI on a
working branch. Draft #115 contains only the initial measurement and
lifecycle work. It is incomplete and must not land separately.

Reconcile independent design reviews against the original proposal.
Track each mechanism to implementation, failure tests and recovery proof,
or record why it was rejected and what now meets the requirement. Include
archive readers, verified restore, retention eligibility, content sharing,
bounded corpus queries, incremental newsroom projections, migration and
rollback. A measurement tool alone cannot establish savings or parity.

Review the combined diff at a pinned head with independent reviewers.
Resolve blockers and repeat review after changes. Record which evidence
requires deployment. Keep live migration, reclamation and irreversible
deletion subject to their own evidence and authority boundaries. Opening
or approving the PR grants no permission to discard history.

Use [K23](choir-delivery-and-paper-substrate-2026-12-22.md) for physical
measurement and recovery. Reuse its implementation PR and record the
actual accepted SHA here when available. Keep the editorial experiment
independent of any speculative database migration.

- **S0** measures physical table/index pages, free space and overhead on
  an isolated sealed copy. Report logical kind payload separately. Two
  comparable heads are needed for growth. For each trajectory, prediction,
  evidence link, incident, revision and edition, name the sole writer,
  canonical home, schema, privacy, restore class, indexed keys, hot lookback,
  historical readers and unresolved dependencies. Unknown means retain.
- **S1** keeps active beliefs, subscriptions and cursors working-set sized.
  Resolve older evidence by authorized logical identity through a guest-owned
  catalog, with verified completeness through the requested head. Distinguish
  unavailable, absent and forbidden. Rebuild a lost index. Keep private
  contents and credentials within their authority. Host indexes of permitted
  publications are disposable. No dual canonical writes.
- Commit incremental updates with their cursor. Account for time expiry as
  well as event sequence. Compare the same lineage, head, clock, calibration
  and eligibility under full reconstruction and incremental reads. Include
  out-of-order arrivals, duplicate delivery, corrections, supersession,
  withdrawal, ties, explicit zero and absent scores. A queued old revision
  must not inherit a later forecast. Verify exact ordered IDs, lead,
  sections, score basis and rendered historical references.
- Drill cold loss, corrupt index, restart mid-update, stale readers and old
  snapshot plus tail on d@e. Refuse incomplete results. Record restore time,
  resident memory, bytes and read amplification against K23 budgets. Prove
  byte-equivalent authorized history and current witnesses before proposing
  any reclamation. Package-specific eligibility, reader-first rollout, replay
  and rollback require their own reviewed change. No age-only retirement.

## Decision protocol

Before either arm sees the holdout, freeze a consecutive seven-day intake
window, ordered arrival and availability times, baseline SHA, judge and model
versions, cost schedule, edition clocks and input hashes. Preserve privacy.
Use one earlier development window to fix the rubric, minimum informative
sample and uncertainty method. Blind independent labels to arm and placement.
Label incident identity, valid separate angles, lead-worthy developments,
primary and secondary sections, and citation support. Resolve disputes before
unblinding. Missing observations are reported. An inadequate sample cannot pass.

Replay both arms at each original cutoff with identical available evidence
and no future leakage. Keep new external effects out of replay. Log costs for
capture matching, beat and front decisions, research, writing, scoring,
embeddings, retries and failed work. Report tokens, calls, spend, latency
and backlog per day and per distinct correctly covered incident. Count
shared work once and include model overhead even on days with no publication.
Use comparable authorized prices. No arbitrary inference quota or pacing.

For promotion require fewer redundant openings and lower total tokens per
correctly covered incident, no higher spend per such incident, no loss of
incident recall or citation support, and no increase in false merges.
Require higher blind top-ten consequential-event recall and fewer primary
section errors. Check lead choices and missed stories by beat, forecast
calibration against neutral predictions at matured horizons, delivery delay
and queue age under bursts. Require no sustained backlog growth or worse
p95 time to a material update. Fail closed on privacy, recovery or parity
errors. An inconclusive comparison does not authorize rollout. If quality
improves but costs rise, inspect redundant wakes and shared investigation
reuse before expanding. If distinct incidents collapse, revisit identity
before changing ranking weights.

Land reviewed stations separately via scripts/land. Keep production writes
on the existing path until the paired and recovery proofs pass. Verify
staging identity, both nodes, scripts/check-live-paper-health after deploy
and after minute seven for guest changes. Stop on P0. Compare Web, phone,
digest and Autoradio against the same edition with documented personalization
and playback differences. Repeat editorial and cost checks for seven live
days and wait for outstanding forecast horizons before claiming learning.
Archive evidence by input hash, deployed SHA, desk trajectory and edition.
