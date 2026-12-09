# D. Our own training data: what exists, what is recorded, whose it is (2026-12-08)

Appendix to [the post-training research report](README.md). One researcher's page, kept as written on 2026-12-08 apart from path clean-up; the report's synthesis is the lead's. Every vendor fact carries its own status and URL.

Lead's correction: this page says "inkling-2-mini" is not in the repository, which is true of the repository; the model itself exists (appendix A).

Researcher D. Read-only. Repository: the `posttraining-research` lane at origin/main. Nothing was run against any server; where a count needs a server it is written as "needs a read-only count on the server (ask the interface)" with the query. File:line citations are to that lane. Web facts carry VERIFIED / RELAYED / NOT FOUND. Note on method: WebFetch summarises pages with a small model, so where I quote a clause I say which tool produced the text; clauses marked "(curl)" or "(pdftotext)" are raw text I extracted myself and grepped.

## 1. Answer in ten lines

1. The Yaegi desk-cell harness already writes most of a (context, program, outcome) triple, but across four stores with four retention clocks, and the join between them is by time, not by id. The program text and the cell output sit only in `tool.result` rows kept 7 days in the working store; the conversation the model saw sits in `run_memory_entries`, kept 7 days after a run ends (except the newest 2 runs per document custodian). The sealed tape keeps all of it on the host, but no read route serves the tape for training.
2. The system prompt is never stored per call: only its sha256 (`internal/toolregistry/toolloop.go:1087,1417`). It is reconstructable from git plus the desk's prompt version, but the version is not written on the model-call row (it is written on commitment records, `internal/types/commitment.go:211-214`).
3. The model-call row keeps the model's text cut to 2,000 characters (`toolloop.go:1395`), message and tool COUNTS, not contents (`toolloop.go:1415-1416`), and lives 14 days. The per-activation `model.served` summary is kept permanently and holds provider, model and token counts.
4. Precommitment records are built, typed and stored as `choir.commitment_record` objects in each computer's own store (`internal/types/commitment.go:252`; `internal/objectgraph/registry.go:169`). Forecast and outcome run in 17 sites; lessons are partial; trust is accuracy-only; do-say for sources and entities is design only (`docs/design/learning-paper-edition-radio-2026-12-08.md`, "As built today").
5. Graph learning (claims, attribution edges, do-say per source and entity, front-page scoring) is not in code. There is no claim node, no `relayed_by` or `published_by` edge, no per-source score. The only data it can start from is the corpus itself (about 250,822 captures and 38,519 story vectors per `docs/system-map.md:296`, a 2026-11 figure) and our own front-page render records (`internal/platform/front_render_record.go`), which exist but are not deployed per the architecture doc.
6. Style corpora are large but mostly not the owner's voice: 1,946 markdown files and about 4.74 million words in `docs/` (1,435 files and 3.34 million outside `docs/archive/`), written mostly by agents. The owner's own quoted words number about 161 dated quotes (about 1,400 words) in 94 files. The paper's published prose lives on the host, not in the repo.
7. Custody: each data kind has one custodian desk with sole read and write, and guest data is owner-private. A training export is therefore a new, owner-authorised act that no desk currently performs; it cannot be a research-desk read.
8. Law today (US): the Copyright Office's Part 3 report is still pre-publication (VERIFIED) and says some training will be fair use and some not; the first appellate ruling (3d Cir., Thomson Reuters v. ROSS, 2026-09-29) found non-generative training not fair use and expressly left generative training open (RELAYED, one law-firm alert; I did not read the opinion). EU: AI Act Art. 53(1)(c) and (d) (VERIFIED on an unofficial reproduction) obliges model providers to honour TDM reservations; the DSM Art. 4 text itself could not be fetched.
9. The model-trace risk is the largest unknown: most cell output on the paper came from Devin `swe-2-flash` (an unofficial client of a private API on one person's session, per our own catalog comment), and Cognition's Platform Terms s.2.3(iii) bar using the Services "to train competing artificial intelligence models" (VERIFIED, curl). Anthropic, OpenAI and AWS Bedrock carry similar clauses (VERIFIED). DeepSeek weights are MIT (VERIFIED); the API/host terms of River, Synthetic and DeepSeek were NOT FOUND.
10. Unknown without the server: how many cell runs, commitment records, stories and captures exist today, and what share of cell output came from which vendor. Queries are in section 5.

## 2. Findings by question

### 2.1 The Yaegi desk-cell harness: what is recorded

What it is. A desk's only tool is `desk_go_eval` (`internal/agentcore/tools_desk.go:588-597`): the model writes one Go "cell" as the `source` argument; a confined worker runs it under Yaegi with `choir.*` verbs that stage intents; the reducer commits the tray atomically and a failed cell commits nothing (`docs/system-map.md` section 4; `internal/agentcore/rlm_reduce.go`). The autoradio desk has NO cell (`docs/current-architecture.md:20`). So the cell dataset is the paper's desks (management, Texture, research, engineering, mail) on whatever computers run them.

Per-turn record, by store, kind and field (all code, read today):

| What | Event/table | Fields that matter | Retention | Where |
|---|---|---|---|---|
| The program the model wrote | `tool.result` event, tool `desk_go_eval` | `arguments.source`, `call_id`, `started_at`, `duration_ms`, `is_error` | 7 days in the working store, except rows a stored run acceptance cites (`internal/store/telemetry_retire.go:44-47,82`) | payload built at `internal/toolregistry/batch_executor.go:114-138` |
| The cell's output (stdout/result JSON) | same `tool.result` | `output` (cut at 100 KiB, `batch_executor.go:209-211`), `output_len`; `full_output` up to 512 KiB when a projection exists (`batch_executor.go:276-281`) | 7 days | same |
| Cell timing, worker, errors | `desk.cell` | `desk_session`, `worker_pid`, `run_id`, `started_at`, `finished_at`, `duration_ms`, `error`, `reuse`, `diag`, `intents` (count), `killed_by`, `worker_exit`, `egress` rows (every `choir.*` call with verb), `egress_calls`, `confinement` (`internal/agentcore/tools_desk.go:818-880`) | 14 days (`telemetry_retire.go:42-44,84`) | no `call_id` in this event |
| Each model call | `loop.progress`, phase `tool_loop` | `llm_provider`, `llm_model`, `model` (as reported), `llm_reasoning_effort`, `input_tokens`, `output_tokens`, `cached_input_tokens`, cache write tokens, `stop_reason`, `tool_calls`, `tool_call_names`, `response_text` (cut to 2,000 chars) and `response_text_chars`, `provider_call_ms`, `messages` and `tools` as counts, `system_sha256`, `last_user_sha256`, `labels`, `desk` (`toolloop.go:1381-1418`) | 14 days (phased loop.progress, `telemetry_retire.go:85`) | |
| Request-side line (before the call) | `loop.progress` phase `provider_call` | live bus only, never appended (`internal/types/event_live_only.go:27-45`; `toolloop.go:1083-1085`) | not stored | |
| Models that served an activation | `model.served` | provider, model, reported model, calls, input/output/cached tokens, switches and their reason (`internal/types/model_served.go`) | kept (DurabilityAcknowledged, `event_durability.go:91`) | per activation, not per call |
| What the model saw and said (the conversation) | `run_memory_entries` (also tape op `ProjectionOpRunMemoryEntry`) | `kind` message / compaction / cell_fate, `role`, `message` (provider-facing JSON, assistant tool_use and tool_result turns), `summary`, `tokens_before`, `model`, `details` (`internal/types/task.go:467-505`) | removed from the working store 7 days after a finished run, newest 2 runs per document-custodian agent kept (`internal/store/run_memory_retire.go:69-72`); the tape keeps them (`run_memory_retire.go:4-9`) | |
| Cell outcome | `cell_fate` run-memory entry | `success` / `failure` / `timeout` plus a reason (`internal/agentcore/rlm_reduce.go:40-42,610-664`) | as run memory | keyed by cell id in the entry |
| Turn-commit reason (Texture only) | lifecycle event `texture_turn_committed` | `Reason`, artifact refs (`internal/store/texture_turn.go:492`, `internal/types/lifecycle.go:62`) | kept (lifecycle) | other desks have no turn-commit reason; they have the reducer receipt `ReductionReceipt{Intents, Cursor, Committed, Fate}` (`rlm_reduce.go:102-108`) |
| Work items | `WorkItemRecord`: objective, reason, authority profile, step and token budgets, status open/completed/cancelled/refused, `ResultRef`, `CreatedByRunID` (`internal/types/trajectory.go:85-109`) | kept (product read) | |
| Retries | `loop.retry` event (context overflow, quota incident) (`internal/types/task.go:EventRunRetry`) | batched durability (`event_durability.go:43`) | not on the retirement list, so kept | |
| Accept / reject | run acceptance records (`internal/agentcore/run_acceptance.go`), judge output; commitment records (below) | | kept | |
| Run header | run row: `RunID`, `AgentID`, `AgentProfile`, `AgentRole`, `TrajectoryID`, `Prompt` (the initial input), `RequestedByRunID`, labels | | kept | `internal/types/task.go:89-130` |

How a reader joins them today: `choir trace run` pairs a `desk_go_eval` `tool.result` with its `desk.cell` "by time containment" with one second of slack (`cmd/choir/trace_run_assemble.go:516-593`) because `desk.cell` carries no `call_id`. Its own list of what the record lacks says: the reason for each call, the prompt each model saw, the record that woke the run, search queries, reasoning text, children's events (`docs/reference/TRACE-RUN.md:46-52`).

Where it lives: per computer. Each computer has one `state.db` (a projection) rebuilt from its hash-chained tape; the host keeps tape segments and receipts (`docs/system-map.md` sections 2-3). Nothing is central except the host's sealed tape and, for the paper, the paper computer's own store. The paper's computer is one computer, so for the paper the data is effectively central in that one tape. On 2026-11-23 its store was 49.7 GiB of which run memory 7.3 GiB; the host held 89 GiB of tape (`docs/system-map.md:221-228`). On 2026-11-14 run memory was 5.1 million rows, 11.2 GB (`run_memory_retire.go:4-6`).

Is it sufficient to reconstruct triples? Partly. Using the tape (not the retired working store):

- Program: yes, from the assistant message in run memory (tool_use `source`) and from `tool.result.arguments.source`.
- Outcome: yes, from the tool_result message, `cell_fate`, and `desk.cell.error`.
- Context: the conversation messages (run-context turn, prompt, earlier cells and results, the host-built digest if it was printed or sent as a message) are in run memory. NOT reconstructable: the system prompt text (hash only; version only via git history and `runtimeprompts.Version`), the `SessionFrame` the host handed the cell (inbox records, doc snapshot, pack, analysis, calibration; `tools_desk.go:812` passes it straight to the worker and no copy is recorded unless the cell printed it), the tool definitions (count only), and the request-side line.
- Reward signal beyond the fate: per-cell success is recorded; downstream value (did the story publish, did the report settle) must be joined through trajectory ids, commitment records and run acceptance. No single "reward" field exists.
- Model identity: per call, 14 days (`llm_provider`, `llm_model`); permanent only per activation (`model.served`). Because the pool moves between models mid-run (`internal/modelcatalog/catalog.go:499-512`), per-activation is not enough to say which model wrote which cell after day 14.

Which models wrote the cells. The default pool is led by Devin `swe-2-flash`, followed by free members, then a paid tail of Bedrock Haiku 5.5 (about 80% of threads), Synthetic DeepSeek (10%) and River DeepSeek (10%) (`catalog.go:499-512`). The catalog says Devin authenticates "with one person's Devin CLI session, an unofficial client of a private API" (`catalog.go:485-489`). On 2026-11-22, `swe-2-flash` carried 1,130 of 1,173 research calls and 1,072 of 1,177 Texture calls in a 3 h window (`docs/system-map.md:278-280`, a measured figure of ours).

### 2.2 Precommitment records and settlements

Status | Evidence. All code read today; theory in `docs/learning-engine.md` (governing).

- Schema: `CommitmentRecord` (`internal/types/commitment.go:252`). Five required fields: `Prediction` (hypothesis, assumptions, alternatives, typed `Questions` with the agent's probabilities, `CommittedAt`), `Observation` (excerpt, `SourceRef`, `ObservedAt`), `Scores` (per scorer: `ScorerModelID`, `ScorerAgentID`, `Self`, answers, probabilities, disagreement), `Discrepancy` (confirmed / qualified / contradicted / answered / unresolved) and `Provenance` (`AgentID`, `ModelID`, `ContextRef`, `Desk`, `RunID`, `Origin`, `PromptVersion`, labels). Optional: `Revision`, `Action`, `Consequences`, typed `Precommit` (question, `Distribution`, `Resolver`, `Rule`, weight, impact class), `Resolve` (verdict, evidence refs), `Disagreement`, `Directive` (escalate / cast / retract / feed / decline / notice), `PSuccess`, `Settlement`, `SubCall`, `Addressee`, `EvidenceRefs`, parent and child ids.
- Stored as an object-graph object of kind `choir.commitment_record` in the guest, tape-backed (`internal/objectgraph/registry.go:169`; comment `commitment.go:13-14`: "never a third store"). Per computer, owner-private for Autoradio turn records (`docs/reference/AUTORADIO-TURNS.md:333-340`).
- Four strokes. Forecast: built in 17 sites (`learning-paper-edition-radio-2026-12-08.md` section 2). Outcome: built for radio (listener act settles), engineering rule precommits, Cast `p_success`, research sub-calls; "the world settles nothing" for the paper. Lesson: built for the radio desk (notebook), absent elsewhere; `CommitmentRevision` has no writer or reader per `learning-engine.md` section 9.1 (dated 2026-11-14; the 2026-12-08 audit says part of that has since changed, so treat as UNVERIFIED which parts). Trust: lease length and act gate from forecast evidence; enforced on third-party desks only, and none exists.
- Evidence for usefulness: 341 settled claims over five arms gave Brier 0.211 vs base 0.238; discrimination, not calibration, is the gap (`learning-engine.md` section 9.2). Whether the radio lessons help is unmeasured (ledger claim C120 open, per the 12-08 design doc).
- Scorecard retention: "leaves the tape for its own permanent table before any retention runs" is a plan; the one deletion that exists today is the 14-day drop of front-importance scores (`internal/frontimportance/scorer.go:43-45`, per the 12-08 design doc).
- Our own ledger: `docs/calibration/claude-ledger.md` holds claims C1 to C258 and `docs/calibration/claims/` holds a further 100 or so one-file claims (101 entries listed; 1 may be a README). These are about Claude's work, not the product's desks.

### 2.3 What the graph learning will produce, by design

Source: `docs/design/learning-paper-edition-radio-2026-12-08.md` (status "undecided", draft) and the owner's words in `owner-direction-autopaper-scale-and-learning-2026-12-08.md`.

| Product | Design says | In code today |
|---|---|---|
| Forecasts and their scores | Paper forecasts of what comes next and which stories will be prominent, scored against the corpus | No. Importance is one model call 1-10 with nothing checking it (`internal/frontimportance/scorer.go:626-650`). The front's history is recorded (`internal/platform/front_render_record.go`; architecture row says built, not deployed as of the row) |
| Do-say score per source and entity ("trust") | Say: a source's report that an event happened. Do: at least N other original publishers carry it within H hours; host code counts | No. `RulePrecommitSayDo` exists (`internal/types/commitment_rules.go:987`) but scores our own engineering desk and "has no caller" |
| Attribution edges | `relayed_by`, `published_by`, claim node with verbatim span, `said_by`, `stated_in`, `rests_on`, `settles` | No. Existing edges: `captured_from`, `cites_capture`, `relies_on` (read by nothing), `mentions_entity` (`internal/objectgraph/registry.go:355-372`). A capture records the feed and item URL (`internal/sources/types.go:111-120`) |
| Dependability of sources, entities, claims | Scores on source and entity nodes, originator carries the claim outcome | No. Only an offline lab exists (`internal/claimslab/doc.go:1-6`). Entity layer is deployed but poor (29% not entities, 24% duplicates, `docs/current-architecture.md:97`) |
| Radio desk | `p_heard` forecast per segment, settled by listener act, lessons in notebook | Built; trust not built |
| Edition | each played story a settled forecast | Not built; the edition text sent to the DJ is hard-coded empty (`mobile/AutoradioLab/radio-bridge.ts:195`, per the design doc) |

Implication for training: the first graph-learning dataset is a corpus plus our own forecast and settlement records; the supervised labels (settled claims) do not yet exist. The design's first cycle for the paper is 40 to 55 agent-hours and its own proof criterion is a hand sample agreeing on 24 of 30 settlements.

### 2.4 Style corpora (counts made locally, 2026-12-08)

Commands, run in the lane root:

```
find docs -name '*.md' | wc -l                                              -> 1946
find docs -name '*.md' -print0 | xargs -0 cat | wc -w                       -> 4,743,007
find docs -name '*.md' -not -path 'docs/archive/*' | wc -l                  -> 1435   (words 3,343,929)
find docs/archive -name '*.md' | wc -l                                      -> 511    (words 1,399,078)
grep -rho --include='*.md' 'owner, 2026-[0-9-]*: "' docs CLAUDE.md | wc -l -> 161 dated owner quotes
  ... in 94 files; the quoted spans total about 1,428 words
find . -name '*.go' | wc -l                                                 -> 4222
```

Largest doc directories (files, words): `design` 159 / 791,939; `problems` 550 / 755,974; `evidence` 173 / 486,146; `reports` 83 / 265,370; `definitions` 80 / 258,583; `research` 46 / 191,087; `reference` 47 / 171,830; `changes` 126 / 79,240; `learn` 7 / 72,452; `calibration` 103 / 61,168.

What is whose voice:
- The owner's own words are small (quotes inside agent-written docs; the three `owner-direction-*` files hold them verbatim). Almost all of the 4.7 million words are agent prose in our house register. As a "style" corpus for the owner this is thin; as a corpus of our house style (doc form, report form, change entries) it is large. For the product "learn a person's style", the relevant data is the person's own writing, which Choir would take from their computer, not from this repo.
- The reporter skill's output: letters are written to `docs/reports/<slug>-YYYY-MM-DD.md` through `--repo`, and the phone copy (PDF) goes to iCloud Drive "Choir Reports" (outside the repo) and optionally to `Reports/` on a Choir computer (the reporter skill's own file, lines on `--repo`). The skill is not in the repo's `skills/`. `docs/reports/` holds 83 files, 265,370 words; how many are reporter letters vs other reports was not counted (UNVERIFIED). Briefings: `docs/briefings/README.md` names `Choir Reports/Choir System Briefing - YYYY-MM-DD.md`; the directory itself holds only the README.
- The paper's own published writing (Autopaper stories): objects of kind `choir.publication` and `choir.publication_version` in the host's object-graph Postgres (`internal/platform/vector_worker.go:123-126`); Texture documents and revisions are in the paper computer's guest store. Shape: title, body text (revisions), citations to captures, an importance score, section labels. Needs a read-only count on the server (ask the interface): `SELECT object_kind, count(*) FROM og_objects WHERE object_kind IN ('choir.publication','choir.publication_version') AND NOT tombstone GROUP BY 1;` (the system map gives 38,519 story vectors as of its 2026-11 reading).
- Autoradio scripts and programmes: per listener, on that listener's computer: a stretch start record, a segment record per spoken segment, a forecast claim, a settlement, an index record (`docs/reference/AUTORADIO-PROGRAMME.md:32-75`); voice turns: `autoradio-turn-req:` and `autoradio-turn-rep:` commitment records with the spoken words, owner-private (`AUTORADIO-TURNS.md:333-355`). Count needs a read-only count on the server for a consenting computer: `SELECT count(*) FROM og_objects WHERE object_kind='choir.commitment_record' AND canonical_id LIKE '%autoradio-turn-rep:%';` (guest `state.db`, table name from `internal/objectgraph/sql_store.go:231`; whether the id appears in `canonical_id` that way is UNVERIFIED).
- Code as a corpus for harness work: 4,222 Go files; `internal/yaegikernel` has 99 test files; `internal/runtimeprompts/overlays/*.yaml` hold the desk role prompts with worked cells ("a graph-first worked cell", `docs/current-architecture.md:84`). These are curated examples with known-good behaviour and are usable as a seed set, but I did not count cell snippets (a grep for `source := \`` found 13 literal sources in tests; the real count is higher because many tests build cells differently, UNVERIFIED).

### 2.5 What would have to be logged from now (proposals only; I change nothing)

Goal: by late December, a training export of (context, program, outcome, model) that survives retirement. Classes are mine, under CLAUDE.md's table; any change to retirement or the tape is red.

| # | Missing | Add where | Class |
|---|---|---|---|
| L1 | Prompt version and system-prompt identity on every model-call row (today only `system_sha256`) | `internal/toolregistry/toolloop.go:1381` payload: add `prompt_version` (from `runtimeprompts.Version(desk)`, as `internal/agentcore/inert_judge.go:24-26` does) and the overlay version | orange (new field in a durable run event) |
| L2 | A `call_id` on `desk.cell` so cell and result join by id, not time | `internal/agentcore/tools_desk.go:818` cellEvent; the call id is available from the tool context that `batch_executor.go:114` uses | orange |
| L3 | One permanent per-cell triple record written at reducer commit: `call_id`, run id, desk, model provider and id (per call), source sha256 and the source or a content-addressed ref, output ref, `cell_fate`, intent kinds, labels, prompt version | new record kind written next to `RecordCellFate` (`internal/agentcore/rlm_reduce.go:632-664`); content in the file CAS rather than events | red (new record on the tape; retention interaction) |
| L4 | Exempt the rows an export needs, or copy them first: `tool.result` (7 d), `desk.cell` and `loop.progress` (14 d), `run_memory_entries` (7 d) | `internal/store/telemetry_retire.go:42-44,79-85`; `internal/store/run_memory_retire.go:69-72`. Preferred: L3 plus a cold export, leave retirement alone | red |
| L5 | The `SessionFrame` summary: which inbox record ids, doc revision id and pack the cell was handed | `tools_desk.go:812` at the `EvalFrame` call: record ids and hashes only, not contents | orange |
| L6 | Reward join: trajectory outcome per cell (story published, report settled, held, rolled back) as a derived record | new, written by the reducer or a host job from existing lifecycle events | orange |
| L7 | Per-computer training consent and rights class (owner act on the tape): `own_use`, `service_tuning_only`, `none`; stamped into L3 | a new owner act in the platform's `owner_act_receipts` path (`internal/platform/owner_acts.go:59`) and the L3 record | red (auth and session adjacent; owner act) |
| L8 | Vendor-terms class per model call (`training_on_outputs_allowed`: yes / no / unknown), derived from provider and model | in L3 from the catalog (`internal/modelcatalog/catalog.go`) | yellow if a table in the catalog; orange if enforced in the export |
| L9 | Attribution on captures: `relayed_by`, `published_by`, original URL and outlet at capture time | `internal/sources/types.go:111-120` and the capture writer; the design doc's attribution-first step | orange |
| L10 | Rights signals at fetch (robots verdict, TDM reservation, paywall state) | `Item` already has `SourceTOSClass`, `SourceRobotsPolicy`, `StoreBodyPolicy` (`internal/sources/types.go:130-135`), filled from `internal/sources/registry.json` (253 sources). Whether any code reads robots.txt or TDMRep at fetch was NOT verified today; the Oct 2026 survey said absent (`docs/research/autopaper-media-and-rights-2026-10-14/repo-media-survey.md:69`) | orange |
| L11 | Permanent scorecard table for forecast/outcome pairs and importance scores (the 14-day drop of importance scores loses a label source) | `internal/frontimportance/scorer.go:43-45` | red (evidence and projection) |
| L12 | On-device Autoradio forecast and settle records (none exist on the device) | design doc "Named later items" | orange |

### 2.6 Whose data, and rights

Custody. CLAUDE.md and the doctrine give each data kind one custodian desk with sole read and write; grants flow through custodian leases; research has read-only world-evidence authority; the corpus read verbs are held by the research desk only and are scoped to the run's own owner and computer, never serving owner-private, tombstoned or superseded captures (`docs/reference/CORPUS-REPL.md`, "Custody"). Consequences for a training export: (a) there is no existing desk or grant that may read traces, run memory, Texture documents and the corpus together; an export is a new platform job with an owner act behind it; (b) a user's traces and documents are that user's computer's data and cannot be pooled into the paper's model without that user's separate, recorded consent; (c) the paper's captures and stories are the platform's own data (its own computer), but the capture text inside is third-party; (d) "No hidden dossiers" (`learning-engine.md` rule 2) means anything learned about a person must be readable by them, which a tuned adapter of their style is not unless it can be shown; an open question for the owner.

Where the data is encrypted: the platform has per-computer key escrow tables (`internal/platform/store.go:82-111`), so whether the sealed tape is readable by a platform job without the computer's key is UNVERIFIED and decides whether central export is even possible.

A user's own corpus, an organisation's knowledge. The repo has no multi-user organisation model for knowledge; an organisation's data would be a set of that organisation's computers. Tuning on it makes the organisation the controller of that data and Choir its processor; the processor contract terms are GDPR Art. 28(3) (below).

The paper's OSINT corpus. What the repo concluded (2026-10-14, dated, green research, "not actionable yet" per the owner): learning from lawfully accessed material is "broadly defensible" in the US, EU absent opt-out, Japan and Singapore; not from paywall circumvention or pirated copies; not in the UK for commercial TDM; opt-outs bind us in the EU (`docs/research/autopaper-media-and-rights-2026-10-14/README.md:96-121`). It also records that robots.txt/TDMRep were not read by code. Today's primary reading, by jurisdiction:

| Claim | Status | URL | Read |
|---|---|---|---|
| US Copyright Office, Generative AI Training report (Part 3) is still a pre-publication version, released May 9, 2025; "A final version of Part 3 will be published in the future" | VERIFIED (WebFetch summary of the page) | https://www.copyright.gov/ai/ | 2026-12-08 |
| "The Office expects that some uses of copyrighted works for generative AI training will qualify as fair use, and some will not." Noncommercial research that does not enable reproduction in outputs "likely to be fair"; copying from pirate sources to generate competing content, when licensing is reasonably available, "unlikely to qualify" | VERIFIED (pdftotext of the PDF, lines about 4372-4378) | https://www.copyright.gov/ai/Copyright-and-Artificial-Intelligence-Part-3-Generative-AI-Training-Report-Pre-Publication-Version.pdf | 2026-12-08 |
| "the knowing use of a dataset that consists of pirated or illegally accessed works should weigh against fair use without being determinative" | VERIFIED (pdftotext) | same PDF | 2026-12-08 |
| Third Circuit, Thomson Reuters v. ROSS (2026-09-29): training a non-generative legal search tool on Westlaw headnotes was not fair use; the court did not decide generative training; rehearing requested 2026-11-03 | RELAYED (Ballard Spahr alert dated 2026-10-02, and one search summary) | https://www.ballardspahr.com/insights/alerts-and-articles/2026/10/third-circuit-addresses-fair-use-in-ai-training-but-leaves-generative-ai-questions-unresolved | 2026-12-08 |
| Kadrey v. Meta (N.D. Cal., 2025) partial summary judgment for Meta; Bartz v. Anthropic class settlement of $1.5bn with final approval reported 2026-07-20; OpenAI MDL cross-motions for summary judgment filed 2026-09-04; Second Circuit Raw Story ruling 2026-12-04 on a DMCA theory | RELAYED (search summary of secondary sources; I did not read any opinion) | https://ailawsuittracker.com/blog/fair-use-ai-training/ (listed in results, not fetched) | 2026-12-08 |
| EU AI Act Art. 53(1)(c): providers of general-purpose AI models must "put in place a policy to comply with Union law on copyright and related rights", "in particular to identify and comply with ... a reservation of rights ... expressed pursuant to Article 4(3) of Directive (EU) 2019/790"; 53(1)(d): publish "a sufficiently detailed summary about the content used for training" in the AI Office template | VERIFIED text, on an unofficial reproduction, not EUR-Lex | https://artificialintelligenceact.eu/article/53/ | 2026-12-08 |
| The Commission approved the GPAI Code of Practice; its copyright chapter commits signatories to respect robots.txt and make best efforts for other machine-readable opt-outs; the Commission is facilitating a list of agreed opt-out protocols, no published date found | RELAYED (search summary: CMS, SCL, Bruegel, Slaughter and May pages listed) | https://cms.law/en/gbr/publication/ai-training-vs-copyright-the-eu-s-new-opt-out-debate | 2026-12-08 |
| The Digital Omnibus on AI was published in the Official Journal 2026-07-24; no source found saying it alters Art. 53(1)(c) | RELAYED (search summary) | https://www.cuatrecasas.com/en/global/intellectual-property/art/digital-omnibus-ai-has-been-published | 2026-12-08 |
| DSM Directive Art. 4 (TDM exception, reservation "in an appropriate manner, such as machine-readable means") | NOT FOUND in fetched text (EUR-Lex returned an empty page to WebFetch); the repo's Oct 2026 note cites it | https://eur-lex.europa.eu/legal-content/EN/TXT/?uri=CELEX:32019L0790 | 2026-12-08 |

Practical reading (inference, not legal advice): training on the paper's captured third-party text is the weakest of our corpora, because (i) 132 of 253 sources are `excerpt_only` and 99 `bounded_text`, so most stored text is abstracts and bounded text rather than whole articles (`internal/sources/registry.json`, counted with a python read of the file); (ii) `public_web_preview` sources (73 Telegram channels) have terms we have not read; (iii) EU opt-out evidence is not recorded per capture (L10). Training our own published stories is lower risk than training on raw captures, but those stories quote and summarise sources. A lawyer is needed (the repo's own list of questions is `autopaper-media-and-rights-2026-10-14/README.md`, section 7).

Consent and terms for a per-user or per-organisation tuning service:

| Point | Status | Source | Read |
|---|---|---|---|
| Deletion: the data subject may obtain erasure of personal data "without undue delay", including where consent is withdrawn and no other basis exists | VERIFIED text (unofficial GDPR reproduction, WebFetch) | https://gdpr-info.eu/art-17-gdpr/ | 2026-12-08 |
| Processor contract: processing "only on documented instructions from the controller"; at the end of services the processor "deletes or returns all the personal data to the controller"; a binding contract governs (Art. 28(3)) | VERIFIED text (unofficial reproduction, WebFetch) | https://gdpr-info.eu/art-28-gdpr/ | 2026-12-08 |
| An adapter or model trained on personal data: EDPB Opinion 28/2024, adopted 2024-12-18: AI models trained with personal data "cannot, in all cases, be considered anonymous"; anonymity needs both direct extraction and extraction by queries to be "insignificant"; case by case by supervisory authorities. So an adapter trained on a person's text is presumptively personal data until shown otherwise | VERIFIED (pdftotext of the Opinion, lines 30-37) | https://www.edpb.europa.eu/system/files/documents/2024-12/edpb_opinion_202428_ai-models_en.pdf | 2026-12-08 |
| Can a tuned adapter be "deleted" on request? Technically yes if it is a separate artefact per user (delete the file and every copy and every derivative, including distilled students and merged weights); not if the user's data was mixed into a shared model. This is design inference, not a source. The EDPB opinion lists erasure of "the whole dataset ... and/or the AI model" as a possible supervisory measure (line 1716) | VERIFIED (that sentence), inference (the design) | same PDF | 2026-12-08 |
| GDPR lawful basis (Art. 6) for tuning on a user's own corpus: contract or consent; for an organisation, the organisation's lawful basis with Choir as processor | Not looked up beyond the above; needs a lawyer | | |
| Our own account deletion exists and purges mail, platform data, computers, gateway identity and tape "without an archive" (`docs/current-architecture.md:132`; scope `docs/ship/data-inventory.md` section 7). A training export or a tuned adapter would have to be inside that purge; today it is not, because it does not exist | repo | | |

Model traces and vendor terms. Which vendors' outputs are in our tape: Devin `swe-2-flash` (default pool lead), Bedrock Claude Haiku 5.5 (Autoradio fallback and paid tail), DeepSeek V4.1 Flash 1017 through River and Synthetic (Autoradio primary, paid tail, self-dev), GPT-6 Luna (ChatGPT provider), free OpenRouter and opencode members, and Jev from TypeSafe for System 1 labels (`internal/modelcatalog/catalog.go:127-345,499-549`; `docs/reference/SYSTEM1.md`; `docs/reference/RIVER.md`).

| Vendor | What the terms say about using outputs to train another model | Status | URL | Read |
|---|---|---|---|---|
| Cognition (Devin) Platform Terms, s.2.3 Restrictions, item (iii) | "use the Services to create or develop any competing products or services, including to train competing artificial intelligence models except as expressly approved by Cognition in writing". Same terms, s.3: "Cognition assigns to you all right, title, and interest in Output"; s.3.3.1: Cognition may use Customer Data for model training unless a paid tier opts out. These are the enterprise Platform Terms; the terms for the unofficial CLI-session route we use were NOT FOUND, so which terms bind us is unknown | VERIFIED (curl text, "Last updated" line present) | https://cognition.ai/legal/platform-terms-of-service | 2026-12-08 |
| Anthropic Commercial Terms, s.D.4(a) | customer may not "access the Services to build a competing product or service, including to train competing AI models"; s.B: customer "owns its Outputs" | VERIFIED (WebFetch summary) | https://www.anthropic.com/legal/commercial-terms | 2026-12-08 |
| AWS Service Terms for Bedrock (our Haiku route) | s.50.5: "Except where permitted by the AI Service, you may not use an AI Service to generate Content for the express purpose of training an AI model or service or developing a substantially similar AI model or service" (Amazon Bedrock is in the s.50.1 list). s.50.12.1: third-party models are "Third-Party Content" and their own terms apply; those terms (Anthropic's on Bedrock) were not read | VERIFIED (curl text); third-party model terms NOT READ | https://aws.amazon.com/service-terms/ | 2026-12-08 |
| OpenAI API Business Terms (effective 2026-01-01), s.3.3(e) | Customer will not "except for a Permitted Exception, use Output to develop artificial intelligence models that compete with OpenAI's products and services"; the Permitted Exception allows classifiers and embeddings models not distributed to third parties, and fine-tuning through OpenAI's own services | VERIFIED (curl text) | https://openai.com/policies/business-terms/ | 2026-12-08 |
| OpenAI Terms of Use (consumer, row), "Using our Services" | "Use Output to develop models that compete with OpenAI." Our `chatgpt` provider's actual account type is not stated in the code I read | VERIFIED (WebFetch summary) | https://openai.com/policies/row-terms-of-use/ | 2026-12-08 |
| DeepSeek V4.1 Flash weights | "This repository and the model weights are licensed under the MIT License" (Hugging Face model card, the 1017 snapshot page exists) | VERIFIED (curl text) | https://huggingface.co/deepseek-ai/DeepSeek-V4.1-Flash-1017 | 2026-12-08 |
| DeepSeek API terms; River terms; Synthetic terms | NOT FOUND. DeepSeek: the usual terms URLs returned 404 or 403. River: `/terms` and `/tos` returned 404; its privacy policy says it does not use data "to create, train, or improve foundational or generalized AI models" and never shares with DeepSeek for training (privacy policy lines 86-97, curl), which is about THEIR use of our data, not ours of outputs. Synthetic: pages return a sign-in shell | NOT FOUND | https://river.ai/privacy-policy ; https://synthetic.new/terms | 2026-12-08 |
| TypeSafe (Jev) terms | Terms fetched (3,570 words); a keyword search for `output`, `train`, `compet` found no clause about training on outputs (only the word "competent" in the arbitration section). Absence in a keyword search is not proof; a person should read them | VERIFIED (curl text, absence only) | https://typesafe.ai/legal/terms | 2026-12-08 |
| OpenRouter Terms | s.6.1: the user grants OpenRouter a licence to User Content; "Some Models may store or train on your Inputs ... as described in their Model Terms"; the user is "solely responsible for reviewing the Model Terms applicable to each Model" (curl text). The free members we route through OpenRouter therefore carry their own per-model terms, not read | VERIFIED (curl text); per-model terms NOT READ | https://openrouter.ai/terms | 2026-12-08 |

Reading of the table (inference): for the cells that matter most, the default is "do not train on this vendor's outputs unless written approval or the clause is read as not covering us". Open-weight DeepSeek output is the cleanest (MIT weights), subject to the unread host and API terms. Devin's route is the largest share and the most uncertain. Note the program's own base: training a Choir model on outputs of a model that competes with the vendor is the case these clauses address; whether a Yaegi-harness tuned small model "competes" with Devin, Claude or GPT is a legal judgment for the owner and counsel, not a finding. Our own cells are the model's output, but they also contain our prompts and our context; ownership of Output is assigned to us by Cognition (s.3.1), Anthropic (s.B) and others, and the restriction is a separate covenant.

## 3. NOT FOUND list

- DeepSeek API/platform terms of service (tried the English policy URL on its CDN: 404; platform downloads URL: 403).
- River terms of service (tried `/terms`, `/tos`, `/terms-of-service`: 404). Only its privacy policy was found.
- Synthetic terms (several paths return a sign-in shell).
- Terms that govern the Devin CLI-session route we actually use (only the enterprise Platform Terms were found; the `cognition.com/legal/terms-of-service` URL returned 404 content).
- Anthropic's third-party-model terms as shown on Bedrock (AWS s.50.12.1 points to them; not opened).
- DSM Directive Art. 4 text via EUR-Lex (empty page to the fetch tool).
- The opinions in Bartz, Kadrey and the OpenAI MDL (only relayed summaries).
- A count of cell runs, commitment records, publications and captures (all server-side).
- The model name "inkling-2-mini": not in our repo. The nearest real entry is `thinkingmachines/inkling-2-small:free` on OpenRouter, listed in our catalog as "the owner's intended default model (owner 2026-11-09)", 1,048,576-token window, 403 on OpenRouter when used outside "agentic harnesses" (`internal/modelcatalog/catalog.go:300-315`). That is a catalog comment, not a vendor page; the model research is another researcher's.

## 4. Questions for the owner (each with a conservative default)

1. May traces from the paper's computer be used as training data for a Choir-owned small model? Default: yes for traces whose model is open-weight DeepSeek (MIT) and for our own prompts and outputs of ours; no for Devin, Claude/Bedrock and OpenAI outputs until counsel reads the terms or the vendor approves in writing.
2. Which terms govern the Devin session we use? Default: assume the Platform Terms s.2.3(iii) applies and exclude Devin cells from any training set.
3. Is a training export a new owner act on the tape (L7) with per-computer consent, and is a user's tuned adapter part of the account-deletion purge? Default: yes to both, no export without a recorded owner act.
4. Is the target to train on the paper's captured third-party text at all, or only on our own published stories and our own forecasts? Default: our own stories, forecasts, settlements and attribution records only; no raw captures; keep corpus knowledge for retrieval, not weights.
5. Do you accept the "no hidden dossiers" rule for a tuned style adapter (the user can inspect and delete it)? Default: yes; one adapter per user, deletable, never merged into a shared model.
6. Approve proposals L1 (prompt version on the model-call row), L2 (call id on `desk.cell`) and L3 (permanent triple record) now, since each starts to collect data that is lost after 7 or 14 days. Default: L1 and L2 now (orange, small), L3 and L4 after a seat review (red).
7. Should the 14-day deletion of front-importance scores (a label source) stop now? Default: yes, copy to a permanent table first (L11).

## 5. Bulk table: how much of each exists today

Unit and count are as of the reading; "needs server count" means the query would be run read-only by the interface, never by me.

| Data kind | Where | Unit | Count today | Objective |
|---|---|---|---|---|
| Cell source and output (`tool.result`, `desk_go_eval`) | each computer's `state.db` `events` and tape; 7 day working window | one row per cell | needs a read-only count on the server (ask the interface): `SELECT count(*) FROM events WHERE kind='tool.result' AND json_extract(payload,'$.tool')='desk_go_eval';` for the working window; the tape has all (column names assumed from `internal/store/schema.go:78`, UNVERIFIED) | harness-code |
| Cell timing and module calls (`desk.cell`) | same, 14 days | one per cell | needs server count: `... kind='desk.cell'` | harness-code |
| Model calls (`loop.progress` tool_loop) | same, 14 days | one per model call | needs server count; or `choir trace runs` per computer | harness-code |
| Conversation (`run_memory_entries`) | same table; tape forever | one row per message | 5.1 million rows and 11.2 GB on the paper on 2026-11-14; 7.3 GiB on 2026-11-23 (`run_memory_retire.go:4-6`, `system-map.md:226`). Today: needs server count: `SELECT kind, count(*) FROM run_memory_entries GROUP BY kind;` | harness-code |
| Cell fate | `run_memory_entries` kind `cell_fate` | one per cell | needs server count (same query) | harness-code (outcome) |
| Commitment records | `og_objects` kind `choir.commitment_record`, per computer | one per record | needs server count: `SELECT count(*) FROM og_objects WHERE object_kind='choir.commitment_record';` (per computer; the 2026-11-04 test arms had 341 settled claims) | graph-learning |
| Decision records | kind `choir.decision_record` (built, not deployed per the architecture row) | one per capture decision | 0 deployed as of the doc; needs server count | graph-learning |
| Radio forecasts and settlements | the listener's computer (owner-private) | segment, claim, settlement | needs a read-only count on the server for consenting computers only | graph-learning, style |
| Captures | host disk bodies plus `og_objects` kind `choir.web_capture` | page | about 250,822 vectors in 2026-11 (`system-map.md:296`); 72,993 in the week of 11-15 of which 65% were research reads (`system-map.md:80-81`); needs server count: `SELECT count(*) FROM og_objects WHERE object_kind='choir.web_capture' AND NOT tombstone;` | corpus-knowledge (retrieval); rights-limited |
| Sources registry | `internal/sources/registry.json` | source | 253 (179 rss, 73 telegram, 1 gdelt); body policy excerpt_only 132, bounded_text 99, bounded_release_text 19, bounded_abstract 2, bounded_metadata 1 | corpus-knowledge |
| Published stories | host `og_objects` kinds `choir.publication`, `choir.publication_version` | story, version | 38,519 story vectors in 2026-11; needs server count (query in 2.4) | style, corpus-knowledge |
| Texture revisions | the paper computer's guest store | revision | needs server count | style |
| Entities, edges | corpusd `choir.entity` rows, `mentions_entity` edges | | 6,690 entities and 9,120 lexicon keys on 2026-11-20 (quality poor) | graph-learning |
| Front render records | corpusd `choir.page_render_record` | change of first page | built, not deployed per the row; needs server count | graph-learning (prominence) |
| Docs (house prose) | repo `docs/**/*.md` | file | 1,946 files, 4,743,007 words (1,435 / 3,343,929 outside archive) | style (house), corpus-knowledge |
| Owner's own words | quotes inside docs | quote | 161 dated quotes, about 1,428 words, 94 files | style (owner) |
| Calibration ledger | `docs/calibration/` | claim | C1 to C258 plus about 100 claim files | graph-learning (calibration), not product |
| Go source with cell tests | repo | file | 4,222 Go files; 99 test files in `internal/yaegikernel` | harness-code (seed) |

## 6. Sources (all read 2026-12-08)

Repository (lane `posttraining-research`): `docs/system-map.md`; `docs/current-architecture.md`; `docs/learning-engine.md`; `docs/reference/CORPUS-REPL.md`, `TRACE-RUN.md`, `AUTORADIO-TURNS.md`, `AUTORADIO-PROGRAMME.md`, `CAPTURE-FULLTEXT.md`, `SYSTEM1.md`, `RIVER.md`; `docs/design/owner-direction-autopaper-scale-and-learning-2026-12-08.md`; `docs/design/learning-paper-edition-radio-2026-12-08.md`; `docs/design/owner-direction-posttraining-2026-12-08.md`; `docs/calibration/claude-ledger.md`; `docs/research/autopaper-media-and-rights-2026-10-14/`; the Go files cited by path and line above.

Web:
- https://www.copyright.gov/ai/ (WebFetch)
- https://www.copyright.gov/ai/Copyright-and-Artificial-Intelligence-Part-3-Generative-AI-Training-Report-Pre-Publication-Version.pdf (WebFetch failed on binary; read by curl-equivalent saved file and pdftotext)
- https://www.ballardspahr.com/insights/alerts-and-articles/2026/10/third-circuit-addresses-fair-use-in-ai-training-but-leaves-generative-ai-questions-unresolved (WebFetch)
- https://artificialintelligenceact.eu/article/53/ (WebFetch)
- https://eur-lex.europa.eu/legal-content/EN/TXT/?uri=CELEX:32019L0790 (empty)
- https://www.edpb.europa.eu/our-work-tools/our-documents/opinion-board-art-64/opinion-282024-certain-data-protection-aspects_en and https://www.edpb.europa.eu/system/files/documents/2024-12/edpb_opinion_202428_ai-models_en.pdf (curl, pdftotext)
- https://gdpr-info.eu/art-17-gdpr/ and https://gdpr-info.eu/art-28-gdpr/ (WebFetch)
- https://www.anthropic.com/legal/commercial-terms (WebFetch)
- https://openai.com/policies/row-terms-of-use/ (WebFetch); https://openai.com/policies/business-terms/ (curl)
- https://aws.amazon.com/service-terms/ (WebFetch partial, then curl)
- https://cognition.ai/legal/platform-terms-of-service (curl); https://cognition.com/legal/terms-of-service (404 content)
- https://openrouter.ai/terms; https://typesafe.ai/legal/terms; https://river.ai/privacy-policy; https://synthetic.new/terms (curl)
- https://huggingface.co/deepseek-ai/DeepSeek-V4.1-Flash-1017 (curl)
- Web searches (RELAYED sources only): AI training fair use rulings 2026; EU AI Act GPAI copyright and TDM; Cognition terms; DeepSeek V4 licence.
