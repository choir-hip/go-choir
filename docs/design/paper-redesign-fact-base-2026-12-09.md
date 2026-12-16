# What exists today, as the base for redesigning the paper (fact base, 2026-12-09)

Standing: undecided | kind: wanted | settled-by: the owner's verdict on the draft design that builds on this base

Facts only. No design, no proposal, no recommendation. Code is read at commit 7a04185c2 (main, 2026-12-09); paths are under `internal/` unless they start with `docs/`, `nix/` or `frontend/`. Each fact is one sentence, a cite and a mark. PROVED: the cited line says it. INFERRED: follows from proved facts. UNKNOWN: not read. A doc proves only what the doc says. **[R]** marks a sentence that is a second reader's correction of the first report; the reader wins. Why it was made: the owner ruled (2026-12-09) "we need to do real investigating, fact-finding, and understanding". The owner's words on the paper's structure are in `paper-structure-owner-words-2026-12-09.md` (in git history prior to 2026-12-16) (superseded by [owner-rulings-2026-12-09.md](owner-rulings-2026-12-09.md)). The problem record is [designed-parts-reported-as-plans-then-dropped-2026-12-09.md](../problems/designed-parts-reported-as-plans-then-dropped-2026-12-09.md).

## 1. Texture as an RLM today

- A story's Texture is one agent per document, addressed `texture:<docID>`. (deskmanifest/document_custodian.go:19-21; deskmanifest/manifest.go:372-373; PROVED)
- Each wake makes one run record; the agent runs on the cell path with one tool, `desk_go_eval`. (textureowner/texture_agent_revision.go:726-742; agentcore/tool_profiles.go:321-326, 340-343, 404-424; PROVED)
- A wake needs something armed: a pending update, an owner head revision, an open work item or an unread inbox record. (textureowner/texture_controller.go:600-700; PROVED)
- With nothing armed no run starts, and a settled or cancelled trajectory gets no run. (texture_controller.go:457-478, 678; PROVED)
- A turn ends by parking: the run becomes `passivated`, non-terminal, holding no actor slot, after a 2 minute idle default. (agentcore/management_controller.go:2749; textureowner/texture_agent_revision.go:763-766; provideriface/config.go:30; types/task.go:47-51, 64-66; PROVED)
- A later wake reactivates the same parked run only if the document head still equals the head the run wrote against and the mutation state is pending, stale, or sleeping with wake pressure. **[R]** (texture_controller.go:984-1032; PROVED)
- Otherwise a new run starts, and it carries the prior run's latest checkpoint, the messages after it and its labels only if the run is marked `actor_rewarm_carry_conversation`, its profile is the document custodian and it has no memory entries. **[R]** (agentcore/run_memory.go:98-148; texture_agent_revision.go:774-776; PROVED)
- The mark follows setting `texture.hold_trajectory`, default true; a read error other than not-found counts as off. **[R]** (store/computer_setting.go:189; textureowner/texture_owner_directions.go:127-134; PROVED)
- With the mark off a new run starts from its system prompt and context turn only; no "rewarm digest" exists in code and the comment naming one is stale. **[R]** (agentcore/run_memory.go:128-130; store/computer_setting.go:103-107; PROVED)
- The carry source is the newest completed or passivated run of that agent; a cancelled or failed run is never chosen. (store/run_memory_carry.go:35-58; store/run_memory.go:487-495; PROVED)
- A crash restart cancels every pending, running, passivated and blocked run with fate `interrupted_by_restart`; a planned marker whose drain failed is treated as a crash. **[R]** (runtime.go:3093-3118, 1342-1348; agentcore/planned_restart.go:880-889; PROVED)
- A planned restart passivates runs and starts nothing; one resume happens only if a queued dispatch exists. **[R]** (agentcore/runtime.go:3124-3170; actorruntime/handler.go:668-671; PROVED)
- After a crash the carry source falls to the newest earlier completed or passivated run; a document whose only runs were parked may have none, and its next run starts empty. (INFERRED from the carry-source and crash facts)
- No document record and no run record has a parent field. (types/texture.go:58-87; PROVED)
- A fork's first revision stores `forked_from` naming a published version, and sourced revisions carry source links; neither is a document-to-document field. **[R]** (textureowner/revise_sources.go:187-192; types/texture_provenance.go:65-74; PROVED)
- The only cross-document link between live Texture documents is the master document named by the `texture_root` marker, used only when `texture.root_desk` is on. (textureowner/texture_root.go:122-135; PROVED)
- Code has three sub-RLM shapes, none lasting past one assignment: research children end with the calling cell's deadline, a management task is closed by one Report and cancelled at a planned restart, an engineering assignment may park and wake but is bound to its assignment id. (agentcore/research_children.go:106-114; types/management_task.go:13-18; agentcore/engineering_assignment_fate.go:116-121; PROVED; that none lasts longer is INFERRED from a search)
- Only a Texture document's agent continues its conversation into a new run. (agentcore/run_memory.go:146; store/run_memory_retire.go:27-30; PROVED)
- Model calls per wake, and whether cell variables persist across cells in one run: UNKNOWN.

## 2. The root desk, and what a revision commit writes

- The root desk is the Texture desk of one master document named by a marker; the file says "The root is not a new agent". (textureowner/texture_root.go:3-8; PROVED)
- Setting `texture.root_desk` defaults to false; the owner's POST is its only runtime writer and no deploy config sets it; whether any computer stores `true` is UNKNOWN. (store/computer_setting.go:190; agentcore/computer_settings.go:93-175; PROVED)
- When on, a commit on another document notes a change in process memory; notes coalesce into one digest wake 120 s later, at most 20 an hour. (textureowner/texture_root.go:73-85, 207-209; provideriface/config.go:34-38; PROVED)
- A digest run reads up to 50 documents and 32 KiB of ledger and writes only a revision of the master, refused above 48 KiB. (texture_root.go:44-58; textureowner/texture_turn_runtime.go:235-243; PROVED)
- The root desk code on main landed on 2026-10-25 behind the setting (commit d7831d8a2; PROVED). A later rework of it (lane `root-desk-r3`) was sent back by review six times and stopped on 2026-11-20; nothing of that rework is on main. (docs/problems/texture-root-desk-six-reviews-no-landing-2026-11-20.md:1-4; PROVED as recorded)
- Documents and revisions are `og_objects` rows of kinds `choir.texture_document` and `choir.texture_revision`; the SQL table `texture_revisions` is read and written by no non-test code. (store/graph_store.go:37-38; store/schema.go:359; PROVED)
- Two production revision write paths exist, both to `og_objects`: the trajectory path (revision object, document update, edges `doc_revision` and `rev_parent`), and `Store.createRevision` for a document with no trajectory. **[R]** (store/texture_turn.go:463-490; store/texture.go:506-611; PROVED)
- Both set `VersionNumber` to head plus one, in the document's JSON body. (store/texture.go:461-491; PROVED)
- No sequence orders commits across documents. The orderings are `VersionNumber` per document, `reducer_seq` per trajectory in metadata, caller-stamped `updated_at`, `obj_id` (kept on update), and `arrivalSequence` (computer-wide, used only for execution-request arrival); tape position is not stored for ordinary objects. **[R]** (store/lifecycle.go:41-76, 483-491; objectgraph/sql_store.go:480-510; store/project.go:73-113; PROVED)
- The number of Texture documents: UNKNOWN.

## 3. The paper end to end

Who decides each step is named in each line.

- Host code polls each source on a timer, with no model call; default 15 minutes, backoff to 24 hours. (agentcore/source_schedule.go:26-28, 40-42, 201; PROVED)
- The poll writes captures through the corpus service; a capture id embeds owner, URL and document hash, not the computer. (researchtools/poll_source.go:190, 276; sourcegraph/captures.go:143, 182-183; PROVED)
- Attribution rows are written before the capture and cannot fail it. (sourcegraph/captures.go:242-243; sourcegraph/attribution.go:20-27; PROVED)
- The same tick runs the Jev intake label, queues the event layer and announces one arrival record to management. (agentcore/source_schedule.go:275, 283, 293; PROVED)
- The event layer flushes 60 s after the first queued capture, fed by polls and by research reads; Jev, not a desk, answers whether each capture is an existing event. **[R]** (agentcore/event_layer.go:38, 324, 1004, 1108-1131; agentcore/tool_profiles.go:387-391; PROVED)
- An event id hashes the computer id, so a second paper computer would mint another id for one occurrence. (eventid/eventid.go:20-22; PROVED, INFERRED)
- Rule: p of 0.92 or more joins as a counted member, 0.5 to 0.92 tentative, an answered capture below 0.5 opens a new event, an unanswered capture gets no membership. **[R]** (event_layer.go:652-682, 711-731; PROVED)
- On 2026-11-20 a hand read counted 899 questions: 25 joined, 756 minted, 656 were research reads. (docs/evidence/event-join-rate-hand-read-2026-11-20.md:15-19; PROVED as recorded)
- Event grouping is read by the layer itself, by research's corpus search (events first), and by the owner route `GET /api/autopaper/events`; Texture may read it by permission and no Texture code does. **[R]** (researchtools/corpus_events.go:11-20, 58-65; agentcore/event_api.go:18; objectgraph/reader.go:183-188; PROVED)
- No code reads an event to open a story, feed one, build the arrival record or gate publication; `CaptureEvent` is built only in tests. (agentcore/arrival_task.go; types/story.go:78-79; agentcore/capture_arrival.go:62; PROVED)
- Events reach a story only through a model's reading of research search results. **[R]** (INFERRED from the two facts above)
- The arrival commit mints management tasks of up to 12 captures each, in the same commit; with `intake.labels` off, management is woken instead. **[R]** (agentcore/arrival_task.go:93; yaegikernel/intent.go:123; agentcore/capture_arrival.go:104-111; PROVED)
- A model decides that a story exists: a `management_task` run (10 minutes, 4 slots) chooses feed, decline, or `choir.Cast("texture:new", ...)`. (agentcore/management_tasks.go:40, 49; runtimeprompts/overlays/rlm_management_task_runtime.yaml:25-32; PROVED)
- The host refuses only on shape: a main point of 20 to 240 runes, every candidate answered, "same" refused. (agentcore/management_opening_page.go:57-58, 358, 426; PROVED)
- Candidates are vector neighbours over 14 days, not events; Jev's label names a story and the prompt says to feed it unless the model reads otherwise. **[R]** (management_opening_page.go:35-42; agentcore/intake_labels.go:857; overlay :25; PROVED)
- The host then creates, atomically with the Cast: a story trajectory, a document, an empty seed revision, the agent `texture:<doc>`, an index row; no parent field, no work item. (store/story_open.go:100-264; PROVED)
- `publish: auto` is set by the model's spec and the host has no default; how often the model sets it: UNKNOWN. (store/story_open.go:206-207; store/inbox_records.go:476; PROVED)
- A story is updated by a Feed or Cast from a management task, or by a research Report; no timer or digest exists. (yaegikernel/choir.go:932-957; overlay :25, 28; PROVED)
- Nothing ages or retires a story: the store's reducer never settles a story trajectory, and only a cancel stops one. **[R]** (store/lifecycle.go:2935-2939; agentcore/runtime.go:2567; PROVED)
- Host code decides publication after each revision of a publish-auto story, with no model; it holds on a private embed, no cited source, fewer than 2 distinct outlets, no headline, a stub, not English, or a disclosure refusal. (agentcore/story_publish.go:193, 257-290; textureowner/texture_cell_author.go:531; PROVED)
- The front is not a desk: the corpus service lists `choir.publication` rows newest first. (platform/publication_front.go:253, 300-306; PROVED)
- A scorer runs 10 minutes after its last run ends; it packs as many stories as fit into one Jev call, covers about the newest 100, and asks importance 1 to 10, promo, and 10 section questions from the title clipped to 300 and the first paragraph. **[R]** (nix/choir-home.nix:1330-1339; frontimportance/scorer.go:255, 330-345, 718; PROVED)
- Between story and front the code has flat section tags, a one-sentence `main_point`, `mentions_entity` edges, and `related_story` edges that are off by default; no beat, cluster or topic object exists. **[R]** (sectionlist/house.json; types/story.go:44-45; agentcore/story_relation_verb.go:20-45; store/computer_setting.go:182; PROVED)
- Never checked: no code compares an importance score, a story's rank or any front choice with a later outcome. (grep of readers; INFERRED)
- Live reads (document and run counts by state, calls a day, stories settled, events a day, stored settings) were written and sent to be run on the paper's computer and corpus database; the results are not in, so those counts are UNKNOWN. **[R]** (the reader corrected the call-count query to read `og_objects`, not `choir_events`.)

## 4. Scores and trust today

- Nothing found scores a claim against the world; exhaustiveness is not established. **[R]** (INFERRED)
- Scoring-like checks that exist: a quote check at Write refuses a citation whose quote is not in its capture block, and an event corroboration count (2 distinct origins) is read by research. **[R]** (texturewrite/checks.go:15-19; store/world_event.go:231-232; researchtools/corpus_events.go:113-123; PROVED)
- The sub-call and desk-cast judges are host code calling Jev on the report text alone, so they score a report against its question; the scorer must be `system:` and not a party; they run only if a gateway URL is set. (agentcore/subcall_judge.go:511-527, 663-691; autoputer/run.go:752-755; PROVED; whether every computer has it UNKNOWN)
- `internal/trust` derives a view and never stores it; its inputs are sub-call Casts and settlements, judged desk Casts, breaker trips and owner answers to gated acts; rule precommits are not fed. (trust/view.go:6-41; agentcore/api_trust.go:111-130; PROVED)
- Trust changes behaviour in four places: the act gate for non-first-party app desks, lease policy on a lease request, an install-review input, and cost-anomaly notices. **[R]** (agentcore/act_gate.go:87-111; agentcore/install_review.go:173; agentcore/cost_anomaly.go:39-40; PROVED)
- Whether any of those four has fired on the paper: UNKNOWN. **[R]**
- Rule settlements (`system:rule`) reach a calibration digest pushed only to engineering performer runs, in a salted arm. (agentcore/calibration_feedback.go:69-71, 575-603; PROVED)
- `verify_pass` is stated by management and settled by management's own Verify decision; the trust view excludes it and the digest does not. **[R]** (agentcore/rlm_reduce.go:2008-2029; trust/extract.go:269-274; calibration_feedback.go:366-372; PROVED)
- The owner route `POST /api/calibration/settlements` writes score records that the digest reads; no desk cell can reach it. **[R]** (agentcore/calibration_api.go:112-215; agentcore/tools_product_api.go:224-305; PROVED)
- Doctrine says "the acting desk cannot write its own score"; the code compares no sender with the settling party. (docs/choir-doctrine.md:443; agentcore/calibration_feedback.go:345-356; PROVED)

## 5. Desks across computers

- A guest is bound by the host to one owner and one computer, and a write is admitted only for that pair. (platform/authority.go:54-67, 81-95; PROVED)
- Guests write to the corpus service captures, story publishes (through the proxy), support verdicts, story relations, entities and graph events; generic object and edge writes are host-only. **[R]** (proxy/guest_reach.go:129-134; platform/objectgraph_handlers.go:185-193; PROVED)
- Desk-to-desk mail is a record in one computer's store, and inbox addresses carry no computer. (agentcore/rlm_reduce.go:440-476; store/inbox.go:725-728; deskmanifest/grants.go:497, 580-600; PROVED)
- The one cross-owner pull built is the op-ed feed: the paper polls `/opeds` each minute and `/notices` each five, armed only after it has published, and the verdict step is a Jev call. **[R]** (agentcore/platform_poll.go:31-32, 180-; agentcore/oped_gate.go:232-255; PROVED)
- "The paper is one computer"; the tiers file lists one platform computer. (docs/definitions/choir-autopaper-at-scale-2026-12-08.md:16; computertiers/computer-tiers.json; PROVED as recorded)
- Two platform-class computer identities are configured, so which one publishes the paper is UNKNOWN. **[R]** (vmctl/platform_computer.go:10-15, 454; nix/choir-home.nix:1711; PROVED)
- The protocol draft (`desk@unit` addressing, a mailbox in the corpus service, `settle_by`, per-pair `seq`, desk of record) has no cross-computer code; `CommitmentRecord.ComputerID` is reserved and set on Casts and op-ed records. **[R]** (docs/design/desk-protocol-across-computers-2026-12-08.md:3-5, 77-85; types/commitment.go:338-344; PROVED)

## 6. The first-design mission: what landed and what did not

- The goal file is docs/definitions/choir-first-design-2026-11-22.md; its card reads `status: checkpoint_incomplete`, `closed_on: 2026-12-01`, and its closed note says "G3 to G6 (delegation as a protocol act, the capture desk, the root as designed) are not built". (goal file:322-325; PROVED)
- G1 landed (36ef46900, 2026-11-23): the sub-call spacer and the `management.serial_tasks` setting are deleted; claim C244 is open and the deployed proof is UNKNOWN. (docs/changes.md:323, 357; PROVED)
- G2 landed (f35902963, 2026-11-24): `corpus.read` verbs are registered and held by research; claim C249 is open. (deskmanifest/grants.go:149; PROVED)
- G3 (a creation verb any desk may call) is not built; no such verb is in `internal/` or `cmd/`. (grep; PROVED by absence)
- G4, the capture desk, is not built: no Go, json, nix or yml file names it, and no desk row exists. **[R]** (grep; deskmanifest/manifest.go; PROVED by absence)
- G5 is not built: per-capture management tasks, intake labels and the event layer all run. **[R]** (agentcore/capture_arrival.go:109; arrival_task.go:93; management_tasks.go:339; store/computer_setting.go:180; PROVED; a live run UNKNOWN)
- G6, the root as designed, is not built, and the old root desk is off. (docs/design/desks-and-engine-2026-11-24.md:24; PROVED as recorded)
- Reports: none after 2026-11-24 names the capture desk or G3, and none says the mission was paused. **[R]** (grep of docs/reports; PROVED)
- Docs that say the pieces are not built: the desks-and-engine table, three problem records of 2026-11-24, the inbox note of 2026-11-27, and the closing audit under a column headed "Not built, and where it goes". **[R]** (desks-and-engine:25; docs/inbox.md:368-374; docs/evidence/old-missions-audit-2026-12-01.md:17, 20; PROVED)
- Whether the owner read any of these docs: UNKNOWN.

## 7. Precommitment records in code today

- Record kinds are precommit, report, resolve, disagreement and directive. **[R]** (types/commitment.go:46-50; PROVED)
- A precommit holds a question, a free-keyed distribution, a resolver string, a rule, a weight and an impact class; the host requires only a non-empty distribution. (types/commitment.go:115-127; agentcore/rlm_reduce.go:350-371; PROVED)
- Every Cast and Ask states `p_success`, weight and settlement; when settlement is "recipient", a blind judge scores `p_success`, not the recipient. **[R]** (agentcore/rlm_reduce.go:273-283; types/request_record.go:213-225; types/desk_cast_judge.go:55-68; agentcore/desk_cast_judge.go:79; PROVED)
- Texture's `Write` takes an optional `pSupported`, a probability that a support judge settles. **[R]** (yaegikernel/surface.go:62; textureowner/texture_cell_author.go:401-404; store/support.go:227; PROVED)
- Texture holds no Precommit, Report or Resolve; its hypotheses ride a Cast packet and the recipient's Report settles them. **[R]** (deskmanifest/manifest.go:378-379; store/inbox.go:335-341; PROVED)
- Resolve has no author-equals-resolver check: the host checks only a target ref and a verdict, not that the target exists or is open. (agentcore/rlm_reduce.go:322-328; store/lifecycle_commit_act.go:68-95; PROVED)
- No write-time self-settlement guard exists on these records. **[R]** (rlm_reduce.go:322-374; store/inbox.go:335-341; PROVED)
- The guards that exist read later: trust excludes `self_scored` and `self_fulfilling`, and trust reads none of these records. (trust/extract.go:269-284; agentcore/api_trust.go:111-130; PROVED)
- A desk-written Resolve of a non-rule precommit is read by no score. **[R]** (agentcore/calibration_feedback.go:359-370; INFERRED)
- A precommit's resolver may name the sender's own desk, and a second Resolve of one target is not refused. (agentcore/rlm_reduce.go:350-374, 1527; PROVED, INFERRED)
- Records are `choir.commitment_record` objects in the computer's own store, create-only, with ids that include the computer id. (objectgraph/registry.go:178; store/lifecycle.go:125-127; store/commitment.go:52; PROVED)
- They also ride the host's hash-chained event chain as projection payloads. **[R]** (ledgerwitness/walk.go:14-16, 80-100; PROVED)
- No precommitment record reaches the shared corpus graph: `CommitmentRecord` is in no file of `internal/platform` and no corpus kind holds a forecast, prediction or settlement. **[R]** (grep; objectgraph/registry.go:215, 239, 266, 275; PROVED)
- The one write-back is the calibration digest, to engineering performer runs only; Texture, management and research get none. (agentcore/calibration_feedback.go:67-71, 641-669; PROVED)
- Whether the Texture prompt asks for hypotheses: UNKNOWN.

## 8. What is UNKNOWN, and the read that settles it

- Root desk on, any computer: `SELECT computer_id, json_extract(metadata,'$.value') FROM og_objects WHERE object_kind='choir.computer_setting' AND json_extract(metadata,'$.key')='texture.root_desk'` on the paper's store.
- Stored `texture.hold_trajectory`, `intake.labels`, `research.related_story`: the same query with those keys.
- Texture document, revision and run counts, runs by state, and whether story trajectories ever settle: the live reads of section 3, not yet returned.
- Model calls per wake and per story: count `loop.progress` lines of kind `choir.event` by run and agent.
- Rate at which the model sets `publish: auto`, and existing `succeeds` links: a read of story trajectories.
- Whether the judge is bound on every computer, and whether trust has refused anything: `GET /api/subcalls`, `GET /api/trust`.
- Whether the first-design mission's G1 and G2 were proved on staging (claims C244 and C249 are open): their deployed proofs, not run.
- Which platform computer publishes the paper: vmctl's ownership list.
- Whether the owner read the docs of section 6, and the owner's reply to the three questions of 2026-11-20: not in the repo.
- Whether cell variables persist across cells, and multi-week engineering assignments: read `yaegikernel` session code.
