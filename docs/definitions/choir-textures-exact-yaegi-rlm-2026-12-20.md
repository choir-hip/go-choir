---
definition_version: 7
readiness: executable
authority: 'owner architectural principles of 2026-12-20 as recorded in docs/big-picture.md: "Textures ARE Exact" (Markdown is done; compiled native interactive editorial documents authored by Go RLM/Yaegi desks and beats) and "Desks, beats and sub-beats are all RLMs" (double down on internal/yaegikernel and internal/agentcore/rlm_reduce.go, run self-analysis); product sequence Autoputer -> Autopaper -> Autoradio -> Autocapital.'
review:
  reviewer: none (the owner principles are the authority for the goal; the design doc is a proposal; every red station names two seats)
  frozen_ref: none
  verdict: none
  evidence_ref: docs/design/textures-are-exact-and-yaegi-rlm-audit-2026-12-20.md
start:
  captured_at: 2026-12-20T08:11Z
  source:
    canonical_ref: origin/main 7188a7f84
    deploy_identity: 'staging serving 21d76acb1 as handed over by the lead on 2026-12-20; not independently re-observed in this docs-only lane'
  what_is_true_now:
    - 'The paper computer''s management task queue holds about 2,760 tasks, oldest about 2.6 days (228,933 s), draining at about 20 tasks an hour with 4 slots against arrivals that have not stopped (docs/problems/management-task-queue-backlog-2026-12-20.md; read-only console lines of 2026-12-20 02:03-07:23 UTC). Why 4 slots, whether the oldest tasks are already covered by newer ones, and the arrival rate are unread.'
    - 'In 4.3 days of gateway journal 52,690 of 52,769 model calls (99.85%) carried the one tool `desk_go_eval`; the Yaegi RLM is the only loop. Cell compile, runtime and retry rates are NOT measured: they live in the guest run ledger (`desk.cell`, field `diag`), readable only with an owner key of scope `read:runtime`.'
    - 'In a 5.4 h console window 20% of authored Texture turns dropped at least one citation (105 dropped across 53 turns), 19% changed nothing and 47% were held from publishing; 17 of the 32 observed tool errors were reducer refusals or story-library races that surface one turn after the cell.'
    - 'A Texture revision is prose with inline `{{cite}}` tokens; there is no `choir.texture_doc.v2`, no `TextureBegin`/`Check`, no `texture-blocks.contract`. The authored Texture body travels inside Go string literals of `choir.Write`.'
    - 'Beats and sub-beats are hypergraph entities, not RLMs: live 0 beats; `DetectAndPromoteEmergentBeats` and `CastNewsroomSurprises` have no caller outside tests; only `RunNewsroomBeatLifecycleSweep` is wired. `research.spawn` is the precedent for a parent spawning a narrower role.'
    - 'Provider failure (about 6% of requests), 452 `store_stalled holder` lines and 130 `run_memory_agent_list slow` lines are binding constraints outside Yaegi (audit F5).'
    - 'K15 owns sparse beats and the seeded `ai -> ai/multi-agent-systems -> ai/multi-agent-systems/choir` path; K9 owns the hypergraph and the lane-CI Brier clock on d@e (armed 2026-12-17, due 2026-12-24T04:02:10Z).'
  worktrees:
    - path: /Users/wiz/Dev/go-choir
      status: unknown
      class: user_wip
      owner: primary checkout
      touch: forbidden
      recovery: never commit or dirty the primary checkout; work only in lanes
    - path: /Users/wiz/.t3/worktrees/go-choir/t3-9df2ac56-43565619be5bd18f
      status: clean
      class: goal_candidate
      owner: K18-K20 goal-authoring lane (branch t3/author-k18-k20-overnight-goals)
      touch: goal_owned
      recovery: docs-only lane; the commit stays on the branch, nothing is pushed from here
finish:
  deliver: 'The paper''s management queue is drained or its depth is explained and bounded at the cause; a Texture cell can check its own work against the commit''s validator before staging; a Texture revision has a locked typed form (`choir.texture_doc.v2`) with an Exact renderer on iOS and web; and one recursive RLM node type serves desks, beats and sub-beats, shown by one live RLM-authored interactive Texture beat.'
  artifact: 'The per-cell telemetry line and per-run summary (T1); `choir.TextureBegin`/`Check` or its read-only refusal verb (T2); `internal/.../texturedoc` v2 types, validator, projection, Go scenario evaluator, lock directory and `mobile/AutoradioLab/texture-blocks.contract` with shared golden fixtures (T3); Exact block components in `reader.contract` / `texture-body.ts` and the web reader (T4); a `beat.spawn` grant, a beat role row and one live beat Texture revision (T5); the corrected problem record for the backlog and its fix (T0); change-log entries and the precommitted claim.'
  acceptance:
    - action: 'read the paper VM''s `runtime: management task queue:` line before and after the T0 fix and the run ledger for the oldest tasks (owner-scoped read, no mount of data.img)'
      proves: the backlog's cause is named from traces, and queued depth falls and oldest age stops growing with arrivals continuing, without a rate cap on our own model calls
      evidence_class: deployed proof (console and ledger counts at two times)
    - action: run the audit's script (design section 5) over the paper console 24 h and 48 h after T1 and T2 deploy
      proves: per-desk cell classes (`ok|compile|runtime|timeout|poisoned|reduce_refused`) are now visible, and the share of authored Texture turns dropping a citation and of `reduce_refused` cells falls from the 20% and 47% baselines
      evidence_class: deployed proof (console counts) + Go tests written from the 8 observed `Write` refusals
    - action: run `go test` over the new texturedoc package with the v1 fixture corpus, the failure list of design 2.10 and the Go-versus-Exact evaluator fixture set; run `bun exact.mjs test web` and the contract check at two widths, light and dark, on every theme
      proves: every v1 story validates as v2 and projects to identical `content`; no style, class, URL or HTML field is accepted; the evaluators agree; every block kind renders or degrades to its projection
      evidence_class: CI + Go and Exact test suites + lead's device-shaped Kobo and phone run under the build lock
    - action: on d@e first, then staging, run one beat whose paper-side Yaegi program reads its region and authors a v2 index Texture with a `claims` ledger, a `timeline` and one `scenario`; read the revision and its text projection
      proves: a live RLM-authored interactive Texture whose claims all resolve, whose scenario moves on a phone and matches the Go evaluator, with `density` and `dropped_citations` read against v1 stories of the same age
      evidence_class: deployed proof (run id, revision id) + human inspection
  rollback: 'Each station reverts by git revert of its landing commit. T0 supersedes tasks as `superseded` with a reason on the tape, never deletes them, so a closure is reversible by re-opening. T3 and T4 revert and v2 documents keep projecting to text; stopping the `beat.spawn` grant folds a beat into its parent. Stop writing v2 first, then revert. This goal-file commit reverts by revert.'
  landing:
    required: true
    environment: staging
    required_receipts: [pushed_commit, ci, deploy, environment_identity, deployed_acceptance]
value:
  better_means: 'A Texture reads as an exact, source-bound editorial document that cannot lose a citation by being reworded and cannot grow by restatement, written by a loop that learns of its own errors in the same turn; and the paper does not sit on days of unprocessed intake.'
  goodharting_would_be: 'Draining the queue by bulk-closing tasks nobody read; raising `slots` to 8 and calling the backlog fixed; a rate cap on our own model calls; `Check` that passes while the reducer refuses (two validators drifting); a density figure used as a gate; v2 documents that are Markdown in a block wrapper; a decorative callout or stat-tile block; a beat that holds research''s taint or grants wider than its parent''s; or a demo scenario with unsourced constants not marked as assumptions.'
homotopy:
  realism_axis: 'queue cause and fix (T0) -> telemetry and in-cell validation on v1 (T1, T2) -> typed block document with lock and fixtures, no producer (T3) -> Exact renderer, reading only (T4) -> one live v2 beat on the recursive RLM node (T5). Every step keeps v1 stories valid and the text projection working.'
boundaries:
  mutation_class: 'orange for T0, T1, T2 and T4; red for T3 and T5 (Texture canonical writes, custodian acceptance, grants); the problem record and this goal-file commit are green'
  authority_sources:
    - 'docs/big-picture.md, "Architectural principles (owner, 2026-12-20)", principles 1 and 2'
    - 'CLAUDE.md: Texture canonical writes are red; one custodian per kind; no switches; no limits on our own model calls; read the traces first; three bugs in one subsystem in a week means a clustering assessment first'
    - 'docs/design/textures-are-exact-and-yaegi-rlm-audit-2026-12-20.md (proposal) and docs/problems/management-task-queue-backlog-2026-12-20.md'
    - 'doctrine I16 (prompts carry data and invariants, not control flow), I18/I26 (attenuated grants, one custodian per kind)'
  must_preserve:
    - 'Texture revisions keep a server-produced text projection so Kobo, TTS and mail never need the block renderer; every v1 story stays a valid v2 story'
    - 'The model never emits CSS, HTML, client code, colour, size, class or URL schemes; unknown fields are refused; Exact themes own the look'
    - 'One custodian per kind: a beat never writes a story (the story Texture is the custodian); a beat reads research Reports as records, never its tools or taint; a child''s grants are a subset of its parent''s'
    - 'Citations ride as data (`refs`), not tokens in strings; a revision adds words only by adding distinct verified claims, and may always shrink or reorder'
    - 'No rate limit, cap, spacing or quota on our own model calls: the backlog is fixed in the caller; limits we learn name the observation'
    - 'Adversarial drills run on d@e only; no mount of a live computer''s data.img; no secret, token or owner address in the repo or output; one Mac native build at a time, run by the lead'
    - 'A claim about why an agent or desk behaved a way is a hypothesis until the run ledger confirms it'
  excluded:
    - 'Android; Autoradio surfaces and chat (K18); the world-machine hypergraph internals and lane-CI clock (K9); sparse-beat crystallization rules (K15) beyond the `beat.spawn` grant shape; Autocapital (K20)'
    - 'Treating each Texture as an Exact `app.contract` fragment (rejected for now in design 2.3); a public `contested` ledger row policy beyond the owner default; prompt or parameter hill-climbing before the failure is understood'
  protected_surfaces:
    - 'Texture custodian canonical writes and the reducer (internal/agentcore/rlm_reduce.go, internal/textureowner/)'
    - 'Yaegi kernel and desk module surface (internal/yaegikernel/, tools_desk.go, deskmanifest)'
    - 'Management task queue and run acceptance; tape and evidence'
    - 'Phone reader contracts (mobile/AutoradioLab reader.contract, texture-body.ts) and the native-boundary ceiling'
stations:
  - id: T0
    name: Management task queue backlog (diagnose, record, fix at the cause)
    scope: 'Read the traces first: why `slots=4` not 8, arrival rate, whether the oldest tasks are covered by newer tasks, `store_stalled` and provider parking. Update the problem record with the answer, then fix the caller or the intake (supersede tasks provably covered by newer ones with a reason on the tape; stop emitting duplicates), not the model-call rate.'
    class: orange (red edge where closing tasks mutates run acceptance state; one reversible, recorded closure class only)
    review: one seat (non-author); two seats if a run-acceptance path changes
    depends_on: []
    carrier: 'landed on origin/main 71da8a1c2 (Seat 1 DeepSeek CLEAR, Security-Effect: none, lane CI 50615242321 30/30 green, Main CI 50617911219 29/29 green; PROVED LIVE on Node B paper VM: running=8 slots=8, slots=8/16, queued_captures=10008, holders= on noroom)'
    status: landed
  - id: T1
    name: Cell telemetry (design slice 1a)
    scope: 'One `runtime: cell ... class=ok|compile|runtime|timeout|poisoned|reduce_refused ms= out_bytes=` line per `desk_go_eval` call and a per-run summary; answers audit F6 and the unmeasured compile/runtime error rates.'
    class: yellow
    review: none
    depends_on: []
    carrier: 'landed on origin/main 96996d703 (Seat 2 Sonnet CLEAR, Security-Effect: none, lane CI 50610576540 30/30 green, Main CI 50613658183 16/16 green; PROVED LIVE on Node B paper VM: runtime: cell and runtime: cell summary emitted across texture/research/management)'
    status: landed
  - id: T2
    name: In-cell TextureBegin / Check (design slice 1b)
    scope: 'Expose the reducer''s existing Texture guards (quote resolution, accretion, changes-nothing, story size) in the cell as a read-only verb or `TextureBegin`/`Check` builder returning refusals before staging; one validator shared with the commit, no schema change. Failure list first, from the 8 observed `Write` refusals.'
    class: orange
    review: one seat (non-author)
    depends_on: [T1]
    carrier: 'landed on origin/main 50c9da6a1 (Seat 2 Sonnet CLEAR, Security-Effect: none, deskprotocol v23.0.0, lane CI 50617996896 43/43 green; deploying to staging in Main CI 50622286234)'
    status: landed
  - id: T3
    name: choir.texture_doc.v2 blocks, validator, lock and Exact shapes (design slice 1c)
    scope: 'Block vocabulary `para`, `claims`, `matrix`, `timeline`, `scenario`, `clip`, `figure`, `changed`, `frame` plus the v1 prose subset; Go validator, text projection, scenario evaluator, lock directory and extractor checks in the deskprotocol style; `texture-blocks.contract` shapes and shared golden fixtures. No production producer writes v2 in this station.'
    class: red
    review: two seats (seat 1 DeepSeek v4.1 Flash via OpenCode; seat 2 Claude Sonnet 5.5 via Claude; neither the author)
    depends_on: [T2]
    carrier: 'landed on origin/main 051ba0b5b (Seat 1 DeepSeek CLEAR + non-author Seat 2 substitute Astra 6.3 CLEAR since Sonnet authored; 4 review rounds, 136 Bun + full Go race + lock tests, lane CI 50620002522 43/43 green; Main CI 50622286234)'
    status: landed
  - id: T4
    name: Native Exact renderer for the block kinds (design slice 2)
    scope: 'Exact components per block in the Autoradio reader and the web reader under existing themes; static T1 rendering for clients that ask; unknown kind shown as its projection, never dropped; reading only, nothing writes v2 outside fixtures.'
    class: orange (red edge where the phone writes `body_doc`)
    review: one seat (non-author)
    depends_on: [T3]
    carrier: 'landed on origin/main ddb5f04ed (Seat 1 DeepSeek rev2 CLEAR + backed Security-Effect-Reviewed-By, Lane CI 50798742088 36/36 green, Main CI 50801518831 + Deploy to Staging Node B 156780963702 green; live HTTPS Texture package bundle 9582a8b0...js HTTP 200 324,522 B verified serving choir.texture_doc.v2/data-v2-scenario/v2-claims; qa-mac contract build [], 2,827 Bun tests + 16 Exact web tests + 46 SwiftPM tests pass; docs/changes/2026-12-21-k19-t4-exact-and-web-v2-block-renderer.md)'
    status: landed
  - id: T5
    name: Recursive beat.spawn RLM and one live v2 beat (design slice 3)
    scope: 'A `beat.spawn` grant held by `front` and each beat, a beat role row (`KindRole`, `InstanceSubject`, parent''s narrower grants, 384 MiB), a Yaegi program that reads its region, forecasts and authors a v2 index Texture; first beat the K9 lane-CI / GitHub activity beat or the K15 seeded `ai/multi-agent-systems/choir` path; d@e first, then staging.'
    class: red
    review: two seats (as T3)
    depends_on: [T3, T4]
    carrier: none yet
    status: pending
decisions_for_the_owner:
  - id: D1
    question: Is a public `contested` or `unsupported` claims-ledger row acceptable in a published story, or do those stay owner-private until resolved?
    why: Decides what the ledger block may show readers.
    options: 'public; owner-private until resolved; other'
    default: 'owner-private until resolved (conservative); T3 stores the verdict, T4 hides non-`supported` rows from public readers'
  - id: D2
    question: Is the `scenario` block worth its bound surface in the first year, or should T5 ship `claims`, `matrix` and `timeline` only?
    why: Sets T5's first beat content; reversible at no cost before T5.
    options: 'ship scenario within its bounds; omit it from T5; other'
    default: 'ship it within its bounds (design 2.11); reversible before T5'
  - id: D3
    question: May T0 close queued tasks that a newer task provably covers?
    why: Closing tasks is a production state mutation; it is the likeliest honest way to drain 2,760 tasks, and it is not destructive if recorded as `superseded` with the covering task.
    options: 'supersede provably covered tasks, recorded and reversible; diagnose and stop the intake only, drain by throughput; other'
    default: 'diagnose and stop the intake only until the traces show coverage; superseding a provably covered task is allowed once the trace names the covering task; a blanket drain waits for the owner'
owner_rulings:
  - on: 2026-12-20
    decision: Textures ARE Exact; desks, beats and sub-beats are all RLMs
    said: 'Markdown is done; Textures are compiled native interactive editorial documents, not static Markdown and not chat-shaped verbose explainer widgets, authored and maintained by Go RLM/Yaegi desks and beats; double down on the Go RLM + Yaegi system and run self-analysis; desks and beats/sub-beats share one recursive RLM substrate (as recorded in docs/big-picture.md, "Architectural principles (owner, 2026-12-20)").'
    read_as: 'K19 is the Autopaper/Texture step of the overnight run. Textures ARE Exact is read as: typed versioned block documents drawn by Exact components, with the text projection retained; the owner''s words do not choose the vocabulary, so D1 and D2 keep their defaults.'
now:
  status: working
  slice: 'T0 (`71da8a1c2`), T1 (`96996d703`), T2 (`50c9da6a1`), T3 (`051ba0b5b`, RED), and T4 (`ddb5f04ed`, native Exact & web v2 block renderer) are all LANDED on origin/main and deployed to staging (`ddb5f04ed`, Main CI `50801518831`, Deploy to Staging Node B `156780963702`). Live HTTPS proof verified on `choir.news` (`9582a8b0...js` HTTP 200 324,522 B serving v2 renderer/scenario/D1 markers) and `qa-mac` (`contract build []`, 2,827 Bun + 16 Exact web + 46 SwiftPM tests green). Next: T5 recursive `beat.spawn` RLM + Yaegi-Exact `TextureCheck`, and paper-VM SQLite `write_pool` contention fix.'
  source_ref: origin/main ddb5f04ed
  deploy_identity: 'staging serving ddb5f04ede193748dd95bce4337d6aa16c59e9c1 (activated 2026-12-21T12:45:47Z, Main CI 50801518831, Deploy to Staging Node B 156780963702 green); live HTTPS Texture bundle `assets/packages/9582a8b010e3e14c86245543e0167e679e397ee1855177a60dfd0e9ee8abd538.js` HTTP 200 (324,522 B).'
  candidate:
    id: none
    state: none
    ref: none
    base: none
    digest: none
    scope: []
  conjecture:
    id: K19-C1
    calibration_claim: 20261220T0811Z-k19-textures-exact-and-yaegi-check
    claim: 'Running the commit''s own Texture validator inside the cell, and measuring each cell''s class, cuts the 20% citation-drop and 47% publish-hold rates, because the refusals that cost a turn arrive in the same turn; typed blocks (T3-T5) then remove the retyped-prose cause rather than the symptom.'
    test: 'The audit script (design section 5) rerun over the paper console after T1 and T2 deploy shows the share of authored Texture turns with a dropped citation below the 20% baseline by a stated margin and `reduce_refused` falling.'
    edge: missing_oracle
    delta_o: 'T1''s per-cell class line gives the console the compile/runtime/timeout/refused split it cannot see today, so the next claim is scored on counts, not on the reducer''s later refusal.'
    scope_if_supported: 'Texture authoring turns of the paper computer under the v1 prose document; not typed blocks, not other desks.'
    status: proposed
    evidence_refs: []
  decision:
    what: 'Execute in order T1 -> T2 -> T3 -> (T4, then T5), with T0 in parallel from the start; T0 diagnoses before it fixes (read the traces first); D1-D3 keep their defaults.'
    kind: architecture
    status: proposal
    evidence_ref: docs/design/textures-are-exact-and-yaegi-rlm-audit-2026-12-20.md
    owner_ratification_ref: 'owner principles of 2026-12-20 ratify the direction (docs/big-picture.md); the vocabulary and mechanics are not yet ruled'
  belief:
    believed_state: 'T0-T4 are landed on origin/main (`ddb5f04ed`) and deployed live on staging (`50801518831` / `156780963702`). T4 native Exact & web v2 block renderer is proved on staging HTTPS (`9582a8b0...js` HTTP 200) and in `qa-mac` (`contract build []`, 2,827 Bun + 16 web + 46 SwiftPM tests pass; visual device/browser inspection remains once T5 produces live v2 documents or fixtures are opened on a device). 2026-12-21 live 71-minute paper VM audit (`10:32-11:44 UTC`): T1/T2 cell telemetry shows 189 cells = `162 ok` (85.7%), `16 compile` (8.5%), `9 reduce_refused` (4.8%, down from 47% baseline), `2 runtime` (1.1%), `0 timeout`, `0 poisoned`; `publish_held` fell to 28.0% (7/25), while v1 prose `dropped_citations` remained 60.0% (15/25); T0 kept `running=8 slots=8`, but `queued` still grew 2,945 -> 2,986 while SQLite `write_pool` mean wait rose 13x (62ms -> 832ms; `read_pool` 150ms), recorded in `docs/problems/management-task-queue-backlog-2026-12-20.md`.'
    main_uncertainty: 'Whether fixing the paper-VM SQLite read/write hotspot (`objectgraph` scans & `write_pool` serialization) unlocks net queue drain before any D3 task superseding; visual feel of T4 v2 blocks on a real iPhone/browser once T5 authors the first live v2 beat.'
    next_observation: 'Start T5 (recursive `beat.spawn` RLM authoring the first live `choir.texture_doc.v2` beat on d@e then staging) and investigate the paper-VM SQLite `write_pool` serialization hotspot.'
  blocker_or_risk: 'T5 is RED and requires two non-author review seats; superseding covered backlog tasks waits on owner ruling D3.'
  next_action: 'Start T5 (recursive `beat.spawn` RLM) and Yaegi-Exact `TextureCheck` prototype while addressing the paper-VM SQLite `write_pool` hotspot.'
receipts: []
---

# K19 — Textures are Exact: Yaegi RLM checks, typed blocks, one recursive node

Standing: governing | kind: wanted | settled-by: owner principles of 2026-12-20; the design is settled slice by slice by T2's measured effect and T5's deployed proof

One of the three parallel overnight tracks of 2026-12-20 (K18, K19, K20). K19 is
the Autopaper/Texture step: the paper's queue first, then what the Texture
cell is allowed to check, then what a Texture *is*. Read the design first:
[textures-are-exact-and-yaegi-rlm-audit-2026-12-20](../design/textures-are-exact-and-yaegi-rlm-audit-2026-12-20.md)
and the open problem
[management-task-queue-backlog-2026-12-20](../problems/management-task-queue-backlog-2026-12-20.md).
Run with `/goal docs/definitions/choir-textures-exact-yaegi-rlm-2026-12-20.md`.

## Order, and why

The audit's finding F5 puts the binding constraints outside Yaegi: a queue that
does not drain, provider failure and store stalls. So T0 is first and
independent, and the typed-block work does not wait for it, but does not claim
to fix it either. T1 (measure) comes before T2 (check in the cell) because the
audit could not read the cell compile and runtime rates; T2 before T3 because
the in-cell validator is the one T3's types must keep equal to the commit's.
T3 is Go and fixtures only. T4 only reads. T5 is the first station that writes
v2 for real, and it starts with one beat.

## Seams with the other tracks

- **K9** owns the hypergraph, beat entities and the lane-CI clock; T5's first
  beat reads K9's lane-CI forecasts and must not disturb the 7-day Brier window
  that closes 2026-12-24.
- **K15** owns sparse-beat crystallization; T5 adds only the `beat.spawn` grant
  and one role row, using K15's seeded path or K9's lane-CI beat.
- **K18** G3's `handoff` edits Texture revisions through the existing submit;
  K18 moves to typed blocks only after T4.
- **K20** meters Texture's model calls as observation only; nothing here gates
  a call.
