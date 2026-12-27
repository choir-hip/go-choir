---
definition_version: 7
readiness: drafted
authority: 'PARKED by owner direction 2026-12-27. Exact-only authoring and mandatory Markdown retirement superseded. Historical plan only. See docs/big-picture.md#programmable-textures-and-the-client before reuse.'
review:
  reviewer: none
  frozen_ref: none
  verdict: none
  evidence_ref: none
start:
  captured_at: 2026-12-22T18:44Z
  source:
    canonical_ref: origin/main 3a27d58f58b1c57e913ffc3700f61bab73cf029b
    deploy_identity: unknown
  worktrees:
    - {path: '.', status: clean, class: goal_candidate, owner: K24 author, touch: goal_owned, recovery: t3/exact-textures-cutover}
    - {path: /Users/wiz/Dev/go-choir, status: unknown, class: user_wip, owner: primary checkout, touch: forbidden, recovery: leave in place}
    - {path: /Users/wiz/.t3/worktrees/go-choir/t3-44ea9e49-caa06448d4b2349c, status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: /Users/wiz/.t3/worktrees/go-choir/t3-6c2119fd-b3889e5542eb72c4, status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: /Users/wiz/.t3/worktrees/go-choir/t3-97d433cf-71051db1d39f3181, status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: /Users/wiz/Dev/go-choir/.claude/worktrees/agent-a24101c88f35f9b4e, status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: /Users/wiz/Dev/go-choir/.claude/worktrees/agent-a4985934c4f3ba589, status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: /Users/wiz/Dev/go-choir/.claude/worktrees/agent-a5e1ae4f10af11e01, status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: /Users/wiz/Dev/go-choir/.claude/worktrees/agent-aeb30cf812fbca4b3, status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: /Users/wiz/Dev/go-choir/.lane/trees/acct-old, status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: /Users/wiz/Dev/go-choir/.lane/trees/dl-consent, status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: /Users/wiz/Dev/go-choir/.lane/trees/exr-stack, status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: /Users/wiz/Dev/go-choir/.lane/trees/lane/tiny-voca-assets, status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: /Users/wiz/Dev/go-choir/.lane/trees/lane/tiny-voca-native, status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: /Users/wiz/Dev/go-choir/.lane/trees/p1-st2-forecast-fields, status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: /Users/wiz/Dev/go-choir/.lane/trees/paper-publish-probe, status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: /Users/wiz/Dev/go-choir/.lane/trees/unified-voice-download, status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - path: Other registered worktrees
      status: unknown
      class: other_agent_wip
      owner: respective lane owners
      touch: forbidden
      recovery: Leave all in place. Reconcile the worktree list before execution.
  what_is_true_now:
    - The campaign records K19 T0–T5 landed, including typed documents and in-cell checks. Coverage across deployed writers is unknown.
    - The campaign records K19 T0–T5 landed and `BlockTransclusion` lock `3.0.0` (`bebdbc0a6`) live. Per owner ruling of 2026-12-25, interactive visualizations (`chart`, `graph`, `scene`, pure `StateAt`) are specified as `choir.texture_doc.v4` (lock `4.0.0`, [texture-doc-v4-visualizations-2026-12-25.md](../design/texture-doc-v4-visualizations-2026-12-25.md)), not `3.0.0`. Choir Desk conversion to custodian-accepted v4 Textures is the primary evaluation proving Exact Textures work.
    - No paired authoring costs, complete desk inventory or historical replay comparison were collected in this planning lane.
finish:
  deliver: A person can read, hear and interact with the same Exact revision, from a one-line note to a presentation. Old publications still open as published.
  artifact: Custodian-accepted Exact revisions, their readable text and pinned story references, plus a replayable record of the before and after runs for every desk.
  acceptance:
    - action: >-
        On choir.news use Choir Desk on the drill computer to write and revise a note,
        preview a repository document, and compose a briefing with an interactive graph.
        Reopen each saved revision, operate the graph, listen in Autoradio and embed
        a public block in a drill Autopaper story. Update the source and reopen the story.
      proves: The preview leaves the file unchanged. Speech follows the reading order and describes the graph. The story still resolves the original block, evidence and attribution.
      evidence_class: Deployed proof with run and revision identifiers, independent reader inspection and playback recording
    - action: Repeat the frozen S1 tasks on deployed S2 with the same model and inputs using the calibration claim below. Fetch and independently check every edit.
      proves: Both task groups use fewer tokens per accepted Texture with no rise in compile failures, validation failures or edit rounds per task and no lost content.
      evidence_class: Paired deployed run ledgers and accepted revisions
    - action: >-
        Enumerate registered desks on staging. Match each to a run that creates and edits
        a Texture through custody. Fetch the stored format and open a slide presentation.
        On d@e try a direct write without a lease and a Markdown-only submission after cutover.
      proves: Every persistent agent can propose Exact content, only the custodian commits it, and both invalid writes leave the revision head unchanged.
      evidence_class: Deployed registration inventory, accepted run identifiers and refusal receipts
    - action: >-
        Compare matched full news cycles before and after S4 using K9's scorecard.
        Trace a forecast through publication or refusal, scored outcome and a later
        desk decision. Inspect cited stories on the front page and listen in Autoradio.
      proves: >-
        The live Paper publishes Exact revisions with no regression in useful stories
        per hour, evidence quality, reading or playback at unchanged authorized spend.
        Report progress against K9's 10–16× target separately from the effect of the format change.
      evidence_class: Live Paper counts, scored learning records, fetched stories and independent listening checks
    - action: >-
        Before removal capture historical examples of every stored format and reference
        type. After deployment replay them on d@e from preserved records, compare identifiers,
        content, citations and text, and fetch the original public revisions again.
        Reopen them after a planned drill restart with the producing desk idle.
      proves: Old revisions and pinned embeds survive removal without rewriting history or rerunning their authors.
      evidence_class: Deployed replay comparisons, public reads and unchanged source digests
    - action: Run scripts/check-live-paper-health before each feature wave, after each deploy and again after the minute-7 sweep for guest changes.
      proves: Every required check exits zero. A P0 stops feature work until the Paper is profiled, repaired or reverted and proved healthy.
      evidence_class: Timestamped live checks tied to each deployed commit
  rollback: >-
    Revert the affected station and redeploy the last compatible writer with readers
    for every format already accepted. Restore any removed decoder first. Verify old
    and new reads and Paper health. Never rewind the tape or retract a publication.
  landing:
    required: true
    environment: staging
    required_receipts: [pushed_commit, ci, deploy, environment_identity, deployed_acceptance]
value:
  better_means: An author spends fewer turns getting the intended change onto the page, and a listener gets the same facts as a reader.
  goodharting_would_be: Counting a Markdown string in a new wrapper, dropping citations to save tokens, or counting repeat revisions as fresh stories.
homotopy:
  realism_axis: Increase complexity from a sentence to linked interactive blocks, then widen the desk population while keeping the same custodian and readers.
boundaries:
  mutation_class: red
  authority_sources:
    - Owner ruling of 2026-12-22 below
    - AGENTS.md, docs/choir-doctrine.md and docs/computer-ontology.md
    - K19 for the document contract and K9 for Paper learning and throughput
  must_preserve:
    - One Texture custodian, scoped leases and precommitment records between desks. Research remains read-only on the world and Engineering works inside capsules.
    - Exact controls presentation. Accept declarative blocks only. Preserve structured citations, text for speech and mail, revision identity and private boundaries.
    - Keep the append-only tape and historical decoders. A new edit appends a revision. No switches, new model quotas or additional spending authority.
    - Review and deploy each red station separately. Record its changed claim, any departure from doctrine, protected paths, rollback and independent staging evidence before advancing.
  excluded: [Converting repository files in place, changing grants to permit direct writes, executing generated client code, adversarial drills outside d@e]
  protected_surfaces: [Texture canonical writes and reducer, desk grants and run acceptance, tape and replay, publication and evidence, reader and speech contracts]
stations:
  - id: S1
    name: Prove the full range in Choir Desk
    scope: >-
      Start with K19's typed blocks, `BlockTransclusion` (lock `3.0.0`) and checks.
      Build `choir.texture_doc.v4` (lock `4.0.0`,
      `docs/design/texture-doc-v4-visualizations-2026-12-25.md`) for declarative
      `chart`, `graph` and `scene` blocks plus pure `StateAt`. Keep automatic
      Markdown preview for repository documents during transition. Author a plain
      note, then combine prose, citations and interactive v4 visualization blocks
      produced through Texture custody. Prove speech and public transclusion
      before expanding. Freeze the edit baseline.
    class: red
    review: two seats
    depends_on: []
    carrier: none
    status: pending
  - id: S2
    name: Make agent edits short and easy to check
    scope: >-
      Read failed turns first. Rewrite prompts and the in-cell Yaegi interactive
      Go loop (REPL) around typed builders for a note, a block edit and an ensemble.
      Replace repeated boilerplate with local checks that agree with the commit
      validator and point to the field to repair. Compare tokens per accepted
      Texture, compile and validation error rates per attempt, and edit round-trips
      per task. Include retries and abandoned attempts in the totals.
    class: red
    review: two seats
    depends_on: [S1]
    carrier: none
    status: pending
  - id: S3
    name: Equip every desk and cut over Texture writers outside the live Paper
    scope: >-
      Move every non-Paper Texture desk to Exact-only new revisions and rehearse
      the Paper writer on d@e. Give Management, Research, Autoradio, Engineering
      and all other persistent personal computer agents the same builders and
      submission through custody. Slides are ordered Exact blocks with speaker
      text. Check the registry for missed desks. Reserve live Paper activation for S4.
    class: red
    review: two seats
    depends_on: [S2]
    carrier: none
    status: pending
  - id: S4
    name: Cut over live Autopaper with K9
    scope: >-
      Move the live Texture desk to Exact-only authoring. Link each attempt to
      its prediction, outcome and next decision. Count tokens per story including
      wasted attempts, compile and reducer failure rates, revisions per story,
      distinct useful publications per hour and reader and speech defects.
      Compare with K9 across full cycles and investigate regressions before removal.
    class: red
    review: two seats
    depends_on: [S3]
    carrier: none
    status: pending
  - id: S5
    name: Retire Markdown authoring and redundant renderers
    scope: >-
      After all desks pass, apply Standing Question 3. Search production callers,
      prompts, code comments, docs/, specs/ and skills/ for each retired path and
      symbol. Repair or redirect every reference in the deletion commit and repeat
      the search. Retain the read and replay code required by published revisions.
    class: red
    review: two seats
    depends_on: [S4]
    carrier: none
    status: pending
decisions_for_the_owner:
  - id: D1
    question: Should opening a repository document also save an Exact copy?
    why: An automatic copy can go stale or expose private material.
    options: [Preview only, save a private revision on open]
    default: Preview only. Save through custody on an explicit authoring request.
owner_rulings:
  - on: 2026-12-22
    decision: Sequence and scope of K24
    said: >-
      One more mission to the end of this: deprecating markdown based textures so they're all exact; from pure text notes to the most complex interactive ensembles of content. Rlms will of course need updated/optimized prompts and repls to make this smooth and token efficient. Choir desk is our staging ground before we cutover all texture desks, and give exact texture tools to the rest of the rlms — the cutover when it hits the paper becomes part of the throughput and learning codesign
now:
  status: working
  slice: S1 entry checks and baseline preparation
  source_ref: 3a27d58f58b1c57e913ffc3700f61bab73cf029b
  deploy_identity: unknown
  candidate: {id: none, state: none, ref: none, base: none, digest: none, scope: []}
  conjecture:
    id: K24-edit-cost
    calibration_claim: 20261222T1844Z-choir-desk-exact-edit-cost
    claim: Typed builders and shorter prompts reduce tokens per accepted Texture for both notes and ensembles without more failed checks or edit rounds per task.
    test: Compare S1 and S2 on the frozen paired tasks. If either group fails, inspect its turns and revise the builders before S3.
    edge: missing_oracle
    delta_o: Have an independent reader verify expected changes, citations and interactions against the source after each accepted edit.
    scope_if_supported: Only the measured Choir Desk tasks and model. Paper performance needs its own live evidence.
    status: proposed
    evidence_refs: []
  decision:
    what: Prove Choir Desk first and coordinate the live Paper change with K9.
    kind: operational
    status: settled
    settled_by: owner
    evidence_ref: Owner ruling above
    owner_ratification_ref: Owner direction of 2026-12-22
  belief:
    believed_state: K19 supplies types, a validator and readers, but nothing in production writes v2 and no beat runs. See docs/problems/exact-texture-v2-has-no-live-writer-and-research-scores-itself-2026-12-23.md.
    main_uncertainty: Can a short edit preserve surrounding blocks and evidence without resending the document?
    next_observation: Fetch the first revised note and graph and compare their run ledgers with the requested changes.
  blocker_or_risk: A successful compile can still leave a diagram silent or a citation pointing to a newer revision.
  next_action: When live Paper health passes, land cell failure reason codes, then typed v2 builders, then a private v2 note through the Texture custodian. The order is in the problem record.
receipts: []
---

# K24. Exact Textures from notes to interactive presentations

Standing: governing | kind: wanted | settled-by: owner direction of 2026-12-22

[Choir Desk](../design/choir-desk-rlm-api-v0-2026-12-22.md) is where we
first prove that a one-line note takes one simple authoring action. Add a
diagram to the same note and the reader can explore it, the listener hears
its meaning and a story can cite that exact version.

[K19](choir-textures-exact-yaegi-rlm-2026-12-20.md) supplies the document
and validation rules. [K9](choir-world-machine-learning-engine-2026-12-16.md)
owns the Paper comparison. The [paired trial](../calibration/claims/20261222T1844Z-choir-desk-exact-edit-cost.md)
tests the cost of authoring before other desks adopt the tools.
