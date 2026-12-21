# Textures ARE Exact, and a Yaegi RLM self-audit (2026-12-20)

Standing: undecided | kind: wanted | settled-by: the owner choosing the design; slice 1 landing would start to settle it | note: the lead asked for "working | design"; check-doc-standing accepts only governing, built, undecided or superseded and the kinds exists, decided, wanted or happened, so this is the nearest valid line. Read-only investigation plus design; nothing here was built or deployed.

Class: green (docs). Rollback: revert. Written 2026-12-20 on branch
`t3/textures-exact-yaegi-audit` from `origin/main` at `21095cc54`.

This file does two jobs. Part 1 measures what the Go/Yaegi RLM machinery does
today, from the code and from Node B, and answers what a Desk, a Beat and a
Sub-beat are and how they become one thing. Part 2 designs "Textures ARE
Exact" on top of that. Every number says where it came from. What could not be
measured is said where it matters (section 1.1).

## 0. The short version

1. **Yaegi RLMs are not underused; they are the only loop.** In 4.3 days of
   gateway journal, 52,690 of 52,769 model calls (99.85%) carried the one tool,
   `desk_go_eval`, across research, texture, management and management_task.
   The 79 that did not were Autoradio. The question is not "use RLMs more", it
   is "what does the cell carry".
2. **The loop is already about 97% code, not prose.** Visible prose is an
   estimated 3% of output tokens; 10% of completions carry any prose at all.
   Input dominates: 1,560 M tokens in against 47 M out (33:1), 73% of input
   cached. The verbosity that matters is not in the chat turn. It is inside the
   Go string literals of Texture's `choir.Write` cells, and the host log cannot
   see it.
3. **The tool errors the host can see are semantic, not syntactic.** Of 564
   cells that ran over 30 s in a 5.4 h console window, 532 returned no tool
   error; all 32 that did were commit-time refusals (`reduce:` or a disclosure
   refusal). That is not a compile-error rate: the code returns a cell's own
   compile or runtime error inside the cell result (`result.Error`,
   `result.Stderr`, `tools_desk.go:941`), not as a tool error, so the console
   cannot see it. That rate is in the guest's run ledger (`desk.cell`, field
   `diag`) and was not readable (section 1.1).
4. **Texture's cost is retyped prose.** In the same window 20% of authored
   Texture turns dropped at least one citation (105 dropped across 53 turns), 19%
   changed nothing, and 47% were held from publishing. A document that is prose
   with inline `{{cite}}` tokens loses anchors when prose is retyped, and
   accretes because nothing in the form pushes back.
5. **Desk, Beat and Sub-beat are not the same kind of thing today, and two of
   them are not RLMs.** A Desk is a manifest row with grants, a carrier, a
   sandbox and a loop. A Beat and a Sub-beat are rows in the world-machine
   hypergraph (`desk:newsroom:beat:<slug>`): data with scores, no inbox, no cell,
   no model call. Live: 0 beats. They unify as one recursive node type
   (section 1.6): one manifest shape, instanced per subject, whose children hold
   a strict subset of the parent's grants. Research already works this way
   (`research.spawn`).
6. **Textures ARE Exact** means: a Texture revision is a typed, versioned block
   document (`choir.texture_doc.v2`) whose vocabulary is defined once, as Exact
   `shape`s plus a locked Go schema; it is authored by a Yaegi program that
   verifies before it stages; and it is drawn by Exact's own components under
   Exact's themes. The model never emits CSS, HTML or client code. The server
   projects every block to plain text, so Kobo, TTS and mail keep working.
7. **Three slices**, red where they touch Texture canonical writes
   (section 2.9). Slice 1 is Go-only.

## Part 1. Go RLM / Yaegi self-analysis

### 1.1 Evidence base and its limits

Measured read-only on Node B (`ssh node-b`, root, `journalctl`, `cat`; nothing
written, restarted or mutated; no secret, token or owner address printed or
stored in the repo):

| Source | Window | What it gave |
| --- | --- | --- |
| gateway journal, `inference request`, `chat completion`, `stream complete`, `provider call failed` lines | 2026-12-16 00:00 to 2026-12-20 07:25 UTC (4.3 days; the journal starts 12-16) | 52,769 requests, 49,484 completions: calls by desk and run, messages per call, tools per call, tokens in, out and cached, stop reason, visible text length, tool calls, provider failures |
| paper VM `console.log` and rotations (`vm-state/<paper>/console.log*`) | 2026-12-20 02:00 to 07:25 UTC (5.4 h; 16,310 lines) | `tool loop:` iterations and slow calls with their error text, run cancellations, `runtime: texture cell authored turn` receipts, story publish lines, the management task queue line |

Not measurable from the host, so not claimed:

- **Cell compile error, runtime error and retry rates.** They are `desk.cell`
  events in the guest's run ledger (kept 14 days; the event carries `error`
  and `diag`, `tools_desk.go:823`). `choir trace runs` and
  `choir trace run` read them, but only with an owner API key of scope
  `read:runtime` ([TRACE-RUN](../reference/TRACE-RUN.md)); minting one is a
  write, and mounting the paper's `data.img` is a mutation risk. Neither was
  done.
- **Per-cell latency and the token split between cell code and the prose inside
  string literals.** The gateway logs `text_len` (visible prose) but not the
  size of the tool-call arguments; the prose share below is `text_len / 3.8`
  against `tokens_out`, an estimate.
- **Per-call model latency.** `ttfb_ms` is logged as 0 and the "succeeded" line
  carries no run id. The only latency seen is a cell over the 30 s log threshold
  (`slowToolLogThreshold`, `internal/toolregistry/batch_executor.go:23`).
- **Which desk each model served, exactly.** The request line names desk and
  model; the completion line names neither run nor desk, so token totals are by
  model and call counts by desk, not tokens by desk.

The 5.4 h console window is one slice of one computer (the paper). Ratios drawn
from it are reasons to look, not rates.

### 1.2 The machinery, as the code has it

- **The kernel** (`internal/yaegikernel/`, 37,431 lines, 100 test files): a
  persistent Yaegi interpreter session per activation
  (`session.go`, "Session is a persistent Yaegi interpreter that retains
  variables across sequential eval cells"). Any failure that may have executed
  poisons the session and the broker respawns it. Compile-phase rejections
  preserve it. The model's Go is a fragment, not a program: `cell_normalize.go`
  rewrites full `package main` files, repeated imports, `func main` and
  top-level `x := e` before eval. Five test files exist only for interpreter
  quirks (`cell_leading_decl`, `cell_top_level_define`, `cell_for_init_only`,
  `cell_frames`, `cell_ergonomics`), and the management overlay carries an
  "Error Recovery Doctrine" that tells the model which Go forms do not compile
  at cell top level. That is a standing tax: the model writes Go against a
  dialect.
- **The surface** (`choir.go`, `surface*.go`): the `choir` package a cell calls
  (`Records`, `Cast`, `Ask`, `Write`, `Done`, `Wait`, `ReadCapture`, `Search`,
  `ProductAPI`, ...). `deskModuleSets()` reads each desk's verbs from the
  manifest, so a desk without a row has no verbs.
- **The doorway** (`internal/agentcore/tools_desk.go`, overlays
  `internal/runtimeprompts/overlays/rlm_*_runtime.yaml`): `desk_go_eval` is the
  sole tool, one call per turn, and the overlays say so ("Replaces the JSON tool
  catalog: desk_go_eval is the sole doorway"). Four overlays: management,
  management_task, research, engineering. Texture has no `rlm_*` overlay; its
  prompt lives with the texture profile.
- **The reducer** (`internal/agentcore/rlm_reduce.go`, 2,821 lines): a cell
  stages intents; the reducer validates (`validateCellIntents`), commits the
  tray (`commitTray`) and mails envelopes (`rlmEnvelopeV1`). Failed, timed-out or
  poisoned cells reduce nothing and advance no cursor. A Texture cell's `Write`
  reaches the document custodian through `commitTextureAuthorIntent` ->
  `commitDeskTurn` with a revision identity deterministic per cell, so a replay
  replays the same commit.
- **The protocol** (`internal/deskprotocol/`, locked 1.0.0 to 22.1.0, 39 lock
  files): the locked, versioned surface between desks, with a checker that
  classifies a change as none, patch, minor or major and refuses a too-small
  bump (F1 to F17 in `doc.go`). This is the precedent for locking a Texture
  block vocabulary (section 2.3).
- **The boundary** (doctrine I18, I20, I26): Yaegi is not the security
  boundary. A desk worker runs as its own uid in an empty network namespace
  under Landlock, a deny-by-default seccomp filter and gVisor, in a cgroup
  (768 MiB for management, texture and research; 384 MiB for roles).
  Persisted model source is inert.

### 1.3 Where Yaegi RLMs run in production

From `internal/deskmanifest/manifest.go` (the `system` table) and the gateway
journal for 2026-12-16 to 12-20:

| Desk or role | Manifest | Instance | Carrier | Calls | Runs | Calls per run, median / mean / p90 / max |
| --- | --- | --- | --- | --- | --- | --- |
| research | KindSystem | subject (`research:<doc>`) | desk worker | 20,953 | 1,193 | 15 / 17.6 / 32 / 131 |
| texture | KindSystem | subject (`texture:<doc>`) | desk worker | 18,789 | 5,427 | 2 / 3.5 / 7 / 139 |
| management_task | KindRole, parent `admit.assignment` | none (run role) | desk worker | 10,589 | 2,580 | 3 / 4.1 / 8 / 20 |
| management | KindSystem | per owner | desk worker | 2,359 | 168 | 10 / 14.0 / 26 / 87 |
| engineering | KindSystem | assignment | capsule | not seen in this window | | |
| research_web, research_texture | KindRole, parent `research.spawn` | none | desk worker | counted inside research | | |
| autoradio (not RLM) | | | | 79 | 79 | 1, no tools |

All four active rows were `tools=1` on every call. 32% of research runs
(380 of 1,193) made 20 or more calls. 16% of texture runs were one call.

Beats and sub-beats: no manifest row, no instance, no carrier, no run. See 1.6.

### 1.4 What the trace shows

Gateway journal, 4.3 days, 49,484 completions:

| Model (provider) | Completions | Stop: tool_use / end_turn | Input M | Output M | Cached input | Pure code (no prose, a tool call) | Any prose |
| --- | --- | --- | --- | --- | --- | --- | --- |
| subq-savant-1.4-free (opencode-go) | 14,624 | 14,271 / 353 | 463.2 | 22.59 | 74% | 87% | 13% |
| iceman-contributor-free (opencode-go) | 14,124 | 13,469 / 655 | 393.1 | 14.32 | 72% | 95% | 5% |
| gpt-6-luna (chatgpt) | 14,019 | 13,495 / 524 | 451.5 | 4.59 | 81% | 94% | 6% |
| recursive/flint-v1.1:free (openrouter) | 3,911 | 3,881 / 21 (9 error) | 144.5 | 2.88 | 39% | 82% | 18% |
| meta/muse-ember-1.1:free (openrouter) | 1,170 | 1,123 / 47 | 33.8 | 0.74 | 68% | 53% | 47% |
| DeepSeek-V4.1-Flash-1214 (synthetic) | 1,149 | 1,120 / 29 | 55.0 | 1.42 | 90% | 97% | 3% |
| Inkling-2-Mini (synthetic) | 395 | 363 / 32 | 15.3 | 0.35 | 77% | 90% | 10% |
| all | 49,484 | | 1,560 | 47.0 | 73% | | 10% |

Estimated visible prose: 1.4 M tokens, 3% of output. `end_turn` (a turn with
no tool call, which ends the loop) is 3 to 5% of completions on the main
models.

Console window, 5.4 h, paper computer:

| Measure | Value |
| --- | --- |
| `desk_go_eval` cells over 30 s | 564; duration median 63 s, p90 178 s, max 865 s |
| of those, returned with no tool error (a cell's own compile or runtime error is in its result, not here) | 532 (94%) |
| of those, tool errors | 32, all `reduce:` or `disclosure refused:` |
| error mix | 9 story library moved since the run last read `choir.Stories()` (a race between runs); 8 `choir.Write` refused (4 on a quote or handle that did not resolve, 2 `the story is already N words`, 2 `the Write changes nothing`); 3 `objectgraph sql` context deadline; 2 `source entity graph`; 2 `final report ... has an unread Cast`; 2 disclosure refused; 2 `record cell fate`; 4 one-offs |
| run ends | 18 cancelled `activation budget exceeded: progress deadline reached`; 8 failed `model call exceeded its per-call timeout`; 9 failed on run-memory append or projection (store) |
| Texture authored turns | 261: 204 `revision`, 49 `no_semantic_change` (19%), 8 `wait`; 171 `done` |
| citations dropped by a Write | 53 turns (20%) dropped 1 or more; 105 in total (`texture_dropped_citations`, "its block changed and [the citation] did not travel", `internal/texturewrite/base.go:15`) |
| held from publishing | 122 of 261 turns (47%): 117 for citing fewer than 2 distinct outlets, 4 for a private embed, 1 for no captured source |
| management story choices | 306: 157 feed, 84 open, 65 decline |
| management task queue | `queued=2753 oldest_age_s=217221` at 02:03, `queued=2761 oldest_age_s=228933` at 07:23; 107 tasks closed `done` in the window (about 20 an hour) |

Provider failures in the gateway: about 3,000 in 4.3 days (1,372 of 19,461
requests on 12-16, 7%; 47 of 2,943 on 12-20 to 07:25). Top reasons: every
OpenCode key parked (1,185), OpenRouter 404 (317) and quota 429 (282), OpenCode
429 on every key (260), `context canceled` on read (159), circuit open on a
model (246 across three). Requests per day fell from 19,461 (12-16) to 7,951
(12-19).

### 1.5 Findings

**F1. The RLM is the loop, so "use Yaegi more" is the wrong lever.** Every
active desk is a `desk_go_eval` loop. What varies is how much work a cell does.
Texture's median run is 2 calls, research's is 15 with a tail to 131, so
research is where depth costs: 32% of its runs make 20 or more calls, each
re-reading a context that is 73% cached but still 33 times larger than the
output.

**F2. Prose is hidden in literals, and the host cannot see it.** The model's
turns are almost all code, so the "verbose explainer" failure does not appear
as prose in chat. It appears as a Texture body typed inside a Go string in
`choir.Write("@replace b3 ...")`. The deterministic part of the RLM (Go) carries
the prose; it does not build it. This is the real "falls back to prose": the
program transports text instead of computing a structure. The accretion record
([autopaper-stories-accrete-without-bound](../problems/autopaper-stories-accrete-without-bound-2026-12-19.md):
769 to 3,808 words over 134 revisions, 57 M input tokens, a raw `{{cite}}` in
the body) is the same fact seen in the store.

**F3. The checks that catch Texture's mistakes run after the cell.** Quote
resolution, accretion, "changes nothing" and publish quality are enforced in
the reducer and the owner, so the model learns of a refusal one turn late, from
a `reduce:` error. In the window, 17 of the 32 tool errors were such refusals
or races (8 `Write` refusals, 9 story-library races). The same checks are deterministic Go; nothing stops the cell calling
them first (section 2.6).

**F4. Citations ride on strings, so edits lose them.** 20% of authored turns
dropped a citation. The cause is structural: a citation is an inline
`{{cite handle "quote"}}` token inside a block's text, so rewriting the text
rewrites or drops the token. A typed claim that holds its refs as data cannot
lose them by being reworded.

**F5. The binding constraints are outside Yaegi.** Provider failure (6% of
requests, mostly key and quota state), a 2,761-task management queue whose
oldest task is 2.6 days old and which drains at about 20 tasks an hour against
steady arrivals, and store stalls (452 `store_stalled holder` lines, 130
`run_memory_agent_list slow`) outweigh any visible interpreter error. Fixing
cell syntax first would be the wrong order. The queue is a new problem and is
recorded beside this file
([problems/management-task-queue-backlog-2026-12-20.md](../problems/management-task-queue-backlog-2026-12-20.md)).

**F6. There is no telemetry for the question this audit was asked.** The run
ledger knows each cell's outcome; the console does not. No log line says "cell
ok, compile error, runtime error, timeout, reduce-refused" per desk with its
duration. Slice 1 adds one (2.9).

**F7. Beats are not RLMs, and promotion is not wired.** `desk:newsroom:front`
and `offbeats` are registered at boot as entities
(`bootstrapNewsroomTreesAtBoot`, `wm_newsroom.go:291`). A story's lineage is
attached on open (`inbox_records.go:905`). `DetectAndPromoteEmergentBeats` has
no caller outside tests; only `RunNewsroomBeatLifecycleSweep`
(`wm_horizon_sweep.go:531`) is wired. The K9 live check of 2026-12-17 (0 beats,
0 prominence) is consistent with this reading of the code.

### 1.6 Desk, Beat and Sub-beat: today, target, unification

**Today.**

| | Desk | Beat | Sub-beat |
| --- | --- | --- | --- |
| What it is | a row in `deskmanifest.system` (or an app package row) | an `Entity` in the world-machine hypergraph, id `desk:newsroom:beat:<slug>` | the same, slug `<parent>/<child>`, `ParentEntityID` set; `Store.PutEntity` refuses self-parenting and cycles |
| Identity | name plus instance: per owner, per subject (`texture:<doc>`), per assignment | slug | nested slug |
| Authority | grants (`act.cast`, `doc.read`, `commit.texture_revision`, ...), custody of object kinds (`OwnedKinds`) | none; it is scored | none |
| Runs code | yes: a desk worker (or capsule) running `desk_go_eval` | no | no |
| Has an inbox and a prompt | yes (`Prompt`, `Profile`, `OwnChannel`) | no | no |
| Sandbox and memory | uid 61001 to 61003, `desk_cell` profile, 768 MiB | none | none |
| How it is born | the manifest at boot, or a package install | `RegisterNewsroomBeat` (API route), `DetectAndPromoteEmergentBeats` (unwired) | the same |
| Acts on the world | Cast, Write, Report, Verify, Search | receives forecasts, scores and lessons as events | the same |
| Live | management, texture per story, research per story, engineering per assignment | 0 | 0 |

The in-between case, a Role (`KindRole`: `management_task`, `research_web`,
`research_texture`), already shows the shape beats need: not addressable, born
only through a parent's grant (`Parent: GrantResearchSpawn`), narrower grants
than the parent, `EndsRun`, own memory budget (384 MiB).

**Target** (the world-machine spec, section 3: "Front page RLM -> beat sub-RLMs
(with optional sub-beats) -> persistent, addressable story Texture sub-RLMs",
and "Beats are general": a geographic newsroom, a podcast feed, a code
repository and the Methods desk all run on one primitive).

**One node type.** An RLM node is: an address in the hypergraph; a grant set;
a custody set; a frame (the local region it reads); a carrier; and the four-stroke
obligations (forecast, act, resolve, lesson). The three words are three
positions of one node:

| | Desk | Beat | Sub-beat |
| --- | --- | --- | --- |
| Position | a root of a package, registered by the manifest | a node whose parent is `front` or another desk | a node whose parent is a beat |
| Grants | what the package declares | a subset of its parent's: `act.cast`, `act.report`, `captures.read`, `doc.read`, `texture.turn` for its index document; nothing it cannot pass to a child | a subset of its beat's, narrower again |
| Custody | its own kinds (`OwnedKinds`) | the beat's index document and its forecasts; never a story (the story Texture is the custodian) | its own index document; folded into the parent on dormancy |
| Instance | per owner, subject or assignment | `subject`, the subject being the beat entity | `subject`, nested |
| Born | manifest | promotion (organic density, K9 forecast value, host capacity budget, or an owner seed), the rule of the sparse-beats goal | the same rule, one level down |
| Dies | never (a desk is persistent) | folds back to its parent when dormant, tagged stories kept | the same |
| Runs | `desk_go_eval` | `desk_go_eval` | `desk_go_eval` |

Three consequences, each already half true in code:

1. **No new interpreter, kind or sandbox.** A beat is a `Desk` row with
   `Instance: InstanceSubject`, `Kind: KindRole` (not addressable by the owner,
   only through its parent), `Carrier: CarrierDeskWorker` and the parent's
   narrower grants. `deskmanifest.resolve()` already computes verbs and budgets
   from grants; `research.spawn` is the precedent for a parent spawning a role
   whose grants it holds. The generalisation is a grant, say `beat.spawn`,
   held by `front` and by each beat for its children. Attenuation is the rule
   that makes it recursive: a child's grants are a subset of its parent's, so
   authority never grows downward (doctrine I18, I26).
2. **The hypergraph stays the memory, the RLM becomes the actor.** The entity
   and its `ParentEntityID` already say who is whose child. Making the beat a run
   adds a worker that reads the entity's local region, forecasts, casts down
   surprises (the existing `CastNewsroomSurprises` has no caller either) and
   authors the beat's own Texture.
3. **Stories stay the leaves.** `texture:<doc>` is already a persistent,
   addressable, subject-instanced RLM with sole custody of revisions. A beat
   never writes a story; it Casts to it, the way management does now.

Two honest limits. Capacity: a beat that is a run is a worker with a 384 MiB
budget, so the sparse-beats rule (host capacity budget) is not optional; with 0
live beats today the unification is a design, not a measurement. And research
does not fit the tree: it is subject-instanced per story, fans out to roles,
and holds a taint (untrusted input) that a beat must never inherit. A beat
reads research's Reports as records, never its tools.

## Part 2. Textures ARE Exact

### 2.1 The contrast: OpenAI's Intelligent UI, and what we are not copying

What public coverage says (secondary sources; OpenAI's own post of
2026-12-18 was not retrieved, so check these against it before relying on
them): the model writes one response format that mixes Markdown for prose,
JSX-like tags for components and JavaScript for state and logic, close to MDX;
a server compiles it as it streams, and each client runs the program in a
sandbox and draws native views. Reasons given for leaving HTML: mobile
WebViews crashed and felt like a page inside chat, and generating inline HTML
was slow.
([The New Stack](https://thenewstack.io/chatgpt-intelligent-ui-compiler/),
[LetsDataScience](https://letsdatascience.com/news/openai-explains-how-intelligent-ui-builds-chatgpt-answers-141340af),
[explainx.ai](https://explainx.ai/blog/openai-how-we-built-intelligent-ui-chatgpt-mdx-compiler-runtime-native-renderers-december-2026).
I did not find a primary source naming `useState`.)

| | Intelligent UI (as reported) | Textures ARE Exact |
| --- | --- | --- |
| Unit | a chat turn's answer, ephemeral | a revision of a persistent document, versioned and provenance-linked |
| Who authors | one model call, once | a Yaegi program over verified sources, revision after revision |
| Logic | JavaScript the model wrote, run on every client in a sandbox | none from the model on the client; formulas are data in a closed grammar |
| Validation | compile errors at render | schema, citation, number and shape checks run in the author's cell, before staging, and again at commit |
| Style | the component library | Exact themes only; no style field exists |
| Failure under pressure | explainers that look rich and say little: a card per idea, a widget per number | a block must be paid for with sources; a revision that adds length without adding verified claims is refused |
| Text clients | not the point | every block has a server-made text projection (Kobo, TTS, mail) |

What we keep from the comparison: native drawing instead of a WebView, a
compile step before the reader sees anything, and a small closed component
vocabulary. What we refuse: model-authored client code, and a response format
that rewards looking interactive. "Grade inflation" here means a revision
reads better than it informs. The form must make that expensive.

### 2.2 What a Texture is today

Read from the code:

- A revision holds Markdown `content` and a structured `body_doc` of schema
  `choir.texture_doc.v1`. The server refuses a revision whose `content` is not
  the projection of `body_doc` (400 "content must match derived body_doc
  projection"; `internal/texturedoc/projection.go`, held to the phone by the
  shared fixture `mobile/fixtures/texture-body/projection.json`).
- The node vocabulary is closed and validated (`internal/texturedoc/schema.go`
  `validateBlock`): `paragraph`, `heading` (1 to 6), `bullet_list`,
  `ordered_list`, `list_item`, `blockquote`, `code_block`, `horizontal_rule`,
  `embed`, inline `text`, `hard_break`, `source_ref`, marks `strong`,
  `emphasis`, `code`, `link`. A `source_ref` points at a `SourceEntity` with a
  target kind (`web_url`, `audio`, `video`, `pdf`, `transcript`, `texture_span`,
  `table_cell` selectors among them) and a selector kind
  (`text_quote`, `timestamp_range`, `table_cell`, `data_vintage`, ...). The
  provenance vocabulary is already richer than the prose it annotates.
- The model writes it through one verb, `choir.Write`, a script of directives
  on block aliases (`@replace b3`, `@insert after b2`, `@section`, `@all`) with
  a Markdown subset and inline `{{cite <handle> "quote"}}`
  (`internal/texturewrite/grammar.go`, 7,250 lines in the package).
- Texture is the sole writer (`commit.texture_revision`; custody of
  `choir.texture_revision`, `choir.citation_check`, `choir.support_verdict`,
  `choir.source_entity`, `choir.story_index`).
- Guards against accretion exist and are numeric
  (`texturewrite/accretion.go`: 220, 250, 350 and 1,600 words, read off an
  audit of the newest 1,200 stories whose median is 339 words and 5
  revisions). They measure length and restatement. None measures whether a new
  sentence adds a verified claim.
- The phone reader already treats the node set as open at the edges:
  `mobile/AutoradioLab/texture-body.ts` keeps "an embed, a table, a node type
  this phone has never heard of" byte for byte when the listener edits nearby.
  That is the compatibility seam for new blocks.

### 2.3 Definition: what a Texture artifact is

A Texture revision is **a typed block document plus its provenance graph**, in
one of two forms that always agree:

- **The block document**, schema `choir.texture_doc.v2`: an ordered list of
  typed blocks (2.4), each with a stable id, a kind, kind-specific typed
  fields, and refs to source entities. It is data. It contains no code, no
  markup, no style.
- **The text projection**, `content`: produced by the server from the block
  document, as v1 already requires. Every block kind defines its own
  projection, so a text client never needs the block renderer.

**Where the vocabulary lives, once.** The block set is declared as Exact
`shape`s in `mobile/AutoradioLab/texture-blocks.contract` (the same file kind
as `reader-types.contract`), and as the Go types the validator uses, locked and
versioned the way `internal/deskprotocol` locks the desk protocol: a surface
extracted from source, one lock per version, a checker that classifies a change
and refuses too small a bump, closed enums by default, unknown fields refused
(deskprotocol F1 to F17 apply nearly unchanged). Exact is pre-1.0 with "no API
stability, no backwards compatibility" (EXACT.md), so our own lock, not
Exact's, is what keeps old revisions readable.

**"Compiled natively"** here means: Exact bakes one block-renderer component
per platform (iOS and web today, Android parked until marketing readiness per
the campaign); a document is *data* handed to it, not a program compiled per
document. The stronger reading, each Texture as an Exact `app.contract`
fragment, is rejected for now: it would make every revision a program to sign,
check and ship over the air, it would tie stored history to a pre-1.0
compiler, and it buys nothing the typed blocks do not. It stays open as a later
question, not a requirement.

**Versioned and provenance-linked.** Each revision names its base, and (new) its
`supersedes`: the claim and block ids it replaces. Provenance is the existing
source entity graph, extended so a block, not just an inline span, can carry
refs. A claim's verdict is the existing `choir.support_verdict` record.

### 2.4 The editorial block vocabulary

Rules for every block: it has an id; it names its sources or says it has none
(`derived_from: []` is allowed only for `frame`, at most one per document);
every string is plain text with a length bound; there is no field for colour,
size, font, spacing, position, class or URL scheme. The validator refuses an
unknown key. Bounds below are starting hypotheses taken from the accretion
audit and from phone reading width; each is a claim to settle, not a measured
limit (CLAUDE.md: a limit we invent is the defect, a limit we learn is
allowed).

| Block | Fields (all typed) | What it replaces or adds | Text projection (Kobo, TTS, mail) | Interactive tier |
| --- | --- | --- | --- | --- |
| `para` | spans: `text`, `strong`, `emph`, `quote(text, ref)`, `qty(value, unit, as_of, ref)`, `entity(id)`, `ref(id)` | the v1 paragraph; a citation is a span with a ref id, not a token inside a string | the sentence with numbered refs, as v1 | tap a ref opens the source at its selector |
| `claims` (ledger) | rows: `claim` (one sentence, at most 40 words), `refs` (source entity id plus selector), `verdict` (`supported`, `partial`, `contested`, `unsupported`, from `choir.support_verdict`), `as_of` | the "Outlet X reports ..." run-on; one row per distinct claim, restatements collapse into one row with several refs | "1. claim [refs] (verdict)" lines | filter by verdict; expand a ref |
| `matrix` | columns (at most 6), rows (at most 12), cells: `value` plus optional `ref`, `unit`, `as_of`; a column may be marked `numeric` | a comparison that prose spreads over a paragraph | a Markdown table; numeric columns right-aligned by text | sort by a column |
| `timeline` | events: `at` (instant or interval), `text` (one sentence), `refs`, `status` (`reported`, `confirmed`, `forecast`) | "has until December 6" under a post-deadline headline: a forecast event carries `resolves_by` and is closed by the host | dated list | collapse resolved events |
| `scenario` | params (at most 6): `name`, `unit`, `min`, `max`, `default`, `ref` or `assumption: true`; outputs (at most 4): `name`, `unit`, `expr`; plus the `expr` grammar below | source-bound explorer: the reader moves a number and sees what follows | a table of the outputs at the default and at each param's min and max, computed by the host | sliders, native |
| `clip` | `source` (audio or video entity), `range` (start, end), `fingerprint`, `caption` (one sentence) | a transcluded segment; the podcast clip fingerprint work already relocates exact bytes | caption and a time-coded link | plays in the deck |
| `figure` | `image` (digest or Files path), `caption`, `alt`, `ref` | v1 `{{image}}`; alt is required | caption and alt | tap to open |
| `changed` | `since` (revision id), `added`, `retired`, `reworded` (counts and ids) | host-written, never author-written: what this revision changed, derived from the diff | "Changed since vN: ..." | |
| `frame` | one paragraph, at most 60 words: what this document is and the date range it covers | at most one; the only block allowed with no refs | the paragraph | |
| prose subset | `heading`, `list`, `quote`, `code`, `rule` | unchanged from v1, so every v1 story is a valid v2 story | as v1 | |

**The `scenario` expression grammar is data, never code.** `expr` is an AST of
the closed set: number literals, param references, `+ - * /`, `min`, `max`,
`clamp`, `abs`, `pow` (integer exponent 0 to 4), `if(cmp, a, b)` with `< <= >
>= ==`; depth at most 8, at most 40 nodes, no names outside the block's own
params, no strings, no loops, no calls. It is evaluated by Exact's declarative
`derive` on the client and by a Go evaluator on the server for the projection,
and the two are held equal by a shared golden fixture, the same discipline as
`projection.json`. A scenario whose constants have neither a `ref` nor
`assumption: true` is refused; an assumption is drawn differently (the renderer
decides how), so the reader can see which numbers the sources do not carry.

**What owns the looks.** Exact's themes (`mobile/AutoradioLab/themes.ts`:
`rothko`, `rothko-daylight`, `gzhel`, `newsprint`, `signal`, `lantern`,
`chrome-pastel`, `depth`, `liquid-metal`; the Color Field block and the Gzhel
ornament) decide colour, type, spacing and ornament for every block. A block
has `density` only as an Exact-side presentation choice, never a model field.

### 2.5 Anti-grade-inflation, by construction

What makes a document read better than it informs is cheap decoration and
unbounded growth. The defences are in the form, not in the prompt (doctrine
I16: prompts carry data and invariants, not control flow).

1. **A block is paid for with evidence.** Every block except one `frame`
   carries refs. A card with no source is not representable.
2. **Net-add rule on verified claims.** Extending the existing accretion rule:
   a revision may add words or blocks only if it adds distinct verified claims
   (a claim is distinct when no existing claim has the same normalized
   subject, predicate and ref set; restatement by another outlet adds a ref to
   the existing row, not a row). A revision that adds no verified claim may
   still shrink or reorder (the escape the accretion guard already keeps open).
3. **Closed vocabulary, bounded counts.** Per document, starting bounds
   (hypotheses): at most 1 `frame`, 3 `matrix`, 1 `timeline`, 2 `scenario`, 12
   `claims` rows per ledger and 2 ledgers. A story that outgrows them opens a
   successor (`succeeds`), as the accretion record already prescribes.
4. **No decorative primitives.** There is no callout, key-takeaways card, hero,
   stat tile or pull quote block. A number appears as a `qty` span in a `para`,
   a `matrix` cell or a `scenario` output, never as a free-standing tile.
5. **The host writes `changed`.** The model cannot claim a revision is
   substantial; the diff says what moved.
6. **The measure is public.** The host computes a density figure per revision:
   distinct verified claims per hundred words, plus refs per claim. It is a
   read-only metric on the document (like the prominence figures), a candidate
   for the learning engine's score of Texture desks, never a gate on its own.
   Using it as a target would invite the Goodhart failure this section is
   about, so the hard gates are 1 to 3 and the figure is for audit.

### 2.6 How Go/Yaegi RLMs author and evolve a Texture

Today the cell composes a string and hands it to `Write`. The refusals come
back one turn later from the reducer (F3). The change is to give the cell a
builder that is the same validator the commit uses, and to make the program,
not the model's prose, the thing that holds the structure.

Proposed surface (a texture-desk module, granted by the existing
`texture.turn` and `doc.read`; names are proposals):

```go
// Cell fragment. The model writes the plan; Go does the checking.
base := choir.TextureHead()                 // typed blocks, claim ids, refs, diff-ready
tx := choir.TextureBegin(base)              // a builder; nothing is staged yet

for _, c := range newCaptures {             // captures the frame names
    for _, q := range choir.Claims(c) {     // candidate claims the model extracted
        ref, err := tx.Cite(c.ID, q.Quote)  // exact or tolerant quote match, tier recorded
        if err != nil { continue }          // an unresolved quote is dropped here, with its reason
        tx.Claim(q.Text, ref)               // merges into an existing claim by normalized subject/predicate
    }
}
tx.Timeline("2026-12-06", "vote scheduled", refs...)   // a forecast event gets resolves_by
tx.Retire(oldClaimIDs...)                              // supersedes, so the diff shows it
rep := tx.Check()                           // the commit's own validator and guards, in the cell
// rep.Refusals: unresolved quotes, dropped refs, net-add violation, bounds, raw token leaks
// rep.Density, rep.Changed: what the reducer will write into the changed block
if len(rep.Refusals) == 0 { choir.WriteTexture(tx) } else { /* fix and Check again */ }
```

What is deterministic Go (and so cannot be wrong in the way a prompt can):

- **Source aggregation** and **citation resolution**: `Cite` resolves a quote
  against the capture body with the existing tiers (`quote_tier` exact or
  tolerant) and fails closed; an unverified citation never reaches the
  document, which removes the raw `{{cite}}` leak and the "drops a citation"
  class (F4) by construction.
- **Number verification**: a `qty` span or a matrix cell with a `ref` is
  checked by finding the value in the selected span (`text_quote`) or the
  selected table cell (`table_cell` selector kinds already exist). A number the
  source does not carry is refused, or kept as an `assumption`.
- **Prior-version diff**: `TextureHead` returns claims, not text; `Retire` and
  merge are operations on ids, so "what changed" is computed, not narrated. A
  frame that digests old blocks to 80 characters (the accretion record's belief
  1) is replaced by a claim index with word counts, so the writer sees what is
  already said.
- **Bounds and the net-add rule**: `Check` runs them. The model sees the
  refusal in the same cell and fixes it in the same turn, instead of a
  `reduce:` error after the cell.

What stays model work: choosing which claims the captures support, wording a
sentence, deciding what is a forecast. The program makes those choices
checkable.

**Validated before publication, twice.** The cell's `Check` and the reducer's
commit run the same Go validator (one function, not two copies; the v1 schema
already has `Validate`). Publication adds the outlet-span gate that exists
today (at least two distinct outlets). The Exact side validates too: `contract
check` and the shape lock make a renderer that does not know a kind a build
error, not a silent drop.

**Where it runs.** In the existing Texture desk worker, same sandbox, same
manifest row, no new grants beyond a verb set. The scenario evaluator and the
projection code are pure Go, so they run in the host as well as in the cell.

### 2.7 Sandboxing, security and degradation

- **No client-side model code.** A document is data. The Exact client holds one
  baked renderer; a scenario's `expr` is a closed AST the client's `derive`
  evaluates. There is no `eval`, no JS from the model, no WebView and no HTML
  path. Exact's own data module (`app.ts`, Hermes on native, the browser engine
  on web) is shipped app code, not model output, and does not see a document as
  code.
- **Untrusted text stays text.** Texture is `TaintPrivileged` and reads captures
  that came from the world. Every string in a block is plain text with a length
  bound; there is no raw HTML, no Markdown-with-links field, no URL scheme the
  author chooses. A link is a `ref` to a source entity, and the entity's
  `open_surface` decides what opens (the existing allowed set).
- **Server side.** Yaegi is not the boundary (I18): the Texture worker runs as
  uid 61002 in the `desk_cell` profile (empty network namespace, Landlock,
  seccomp, gVisor, 768 MiB cgroup). `TextureBegin` and `Check` hold no
  credential and no store handle; `WriteTexture` stages an intent like every
  other act, and the reducer still re-validates and commits through the
  custodian. A cell cannot publish what the validator refuses.
- **Bounded cost.** Block counts, string lengths, `expr` size and
  scenario params are bounded, so a hostile or confused cell cannot make a
  revision the phone cannot draw. These are bounds on what an input can
  cause, which CLAUDE.md allows.
- **Degradation, three tiers.** T0 text: `content`, as v1; this is what Kobo
  (a 512 MB device with no local models), TTS, mail and the Autoradio reader's
  speech use. T1 static: the server renders blocks to a fixed layout (a table,
  a dated list, scenario outputs at three points) for clients that draw but do
  not interact. T2 native: the Exact renderer with sliders and filters. A
  client says its tier; the document does not change. The Kobo definition
  (`docs/definitions/choir-kobo-thin-client-and-autoradio-2026-12-20.md`) needs
  T0 and benefits from T1; it asks for no T2.

### 2.8 Backward compatibility and migration

- A v1 document is a valid v2 document: v2 is a superset (the prose subset is
  v1's vocabulary). No stored revision is rewritten. A v1 story's first RLM
  revision under v2 keeps its prose blocks byte for byte and may add typed
  blocks around them.
- `content` stays the projection, so Autoradio's speech, the Kobo reader, mail
  and the web reader of v1 read a v2 revision without knowing about it. TTS
  speaks a `claims` row as a sentence and a `matrix` as its text projection; a
  `scenario` speaks its caption and default outputs.
- Old phones: `texture-body.ts` already preserves an unknown node, and has a
  test for it (failure mode 3 in its header). A phone that does not know
  `scenario` shows its projection, leaves the node alone on edit, and the
  server refuses nothing.
- The Autopaper object graph and published story identities are unchanged: a
  story is still `texture:<doc>` and a published version is still a revision.
- Pins: Exact moves (Exact 3 cutover trial 2026-12-19, iOS and web first,
  Android parked). The lock and the shape file are ours, so a pin move changes
  the renderer, not the stored documents.
- The web Texture editor (`frontend/src/packages/texture`) is a separate editor
  of the v1 schema and is not Exact today. It must keep round-tripping v2
  blocks it cannot edit, as the phone does; moving the web reader to Exact
  rides the K13 cutover.

### 2.9 Rollout: three slices

Each slice names its class, proof and rollback. Texture canonical writes are
red in CLAUDE.md, so any slice that changes what the custodian accepts is red
with two seats (DeepSeek v4.1 Flash via OpenCode and Sonnet 5.5 via Claude; not
the author). Per the Delivery rules each landing commit that is not docs-only
carries `Ring-Expedite` while the expedite rule stands, and an entry in
`docs/changes/`. No switch: the new behavior ships on.

**Slice 1: Yaegi RLM reliability and telemetry, plus the block IR.** Go only.

1a (yellow; rollback: revert). One log line per `desk_go_eval` call:
`runtime: cell run=<id> desk=<d> class=ok|compile|runtime|timeout|poisoned|reduce_refused ms=<n> out_bytes=<n>`
(the class from `res.DiagKind` and the reducer's fate),
and a per-run summary at close (`cells=`, `compile_errors=`, `retries=`,
`prose_chars=`, `call_args_bytes=`). It answers F6 and the two numbers 1.1
could not give. Proof: a Go test over the reducer's outcomes; after deploy,
rerun this audit's script (section 5) and report the new rates.

1b (orange; rollback: revert). Run `Check`'s existing guards in the cell:
expose the reducer's Texture refusals (quote resolution, accretion,
changes-nothing, story-size) as a read-only verb returning the refusal text
before staging. No schema change. Proof: tests written first from the 8 observed
`choir.Write` refusals (4 quote or handle, 2 story size, 2 changes-nothing) (the failure list is
2.10); settled by the share of `reduce_refused` among Texture cells falling,
precommitted as a claim.

1c (red; rollback: revert and stop writing v2). `choir.texture_doc.v2`: the
block types, validator, text projection, Go scenario evaluator, the lock
directory, and `texture-blocks.contract` shapes with the shared golden
fixtures. No producer writes v2 in production in this slice; tests and a
fixtures-only corpus do. Proof: the extractor, lock and step checks pass; every
v1 fixture validates as v2 and projects to identical `content`; the Go and the
contract evaluators agree on the fixture set.

The queue backlog (F5) and provider failures are separate problems with their
own records; Slice 1 does not wait for them, and does not claim to fix them.

**Slice 2: the native Exact renderer.** Orange (renderer) with a red edge where
the phone writes `body_doc`.

Exact components for each block kind in the Autoradio reader
(`reader.contract`, `texture-body.ts`) and the web reader on the Exact web
target; themes untouched; T1 static rendering from the server for clients that
ask; T0 verified on a device-shaped fixture of the Kobo reader (`kobo-read`).
Proof: `bun exact.mjs test web`, the contract `check` at two widths in light and
dark on every theme, the reader-parity tests, and a phone run by the lead on
the Mac under the one build lock (builders do not run native builds, per
CLAUDE.md). Rollback: revert; v2 documents keep projecting to text. This slice
ships v2 reading only; nothing yet writes v2 outside fixtures.

**Slice 3: a live RLM-authored interactive Texture beat.** Red.

First write v2 for real, on one beat with numbers worth exploring and sources
that are already structured: the lane-CI and GitHub activity beat of K9
(`github_actions.lane_runs` is already fetched through the gateway; its
forecasts already have a Brier clock running on d@e since 2026-12-17, to
2026-12-24) and the seeded `ai -> ai/multi-agent-systems -> ai/multi-agent-systems/choir`
path of K15. The beat is the first `beat` node of section 1.6: a role row with
`beat.spawn` held by `front`, a Yaegi program that reads its region, forecasts,
and authors its index Texture with a `claims` ledger, a `timeline` and one
`scenario` (for example CI pass rate against lane count, with every constant
either sourced or an `assumption`). Proof on d@e first (adversarial drills run
on d@e only), then staging: a live run id; a revision whose claims all
resolve; a `scenario` that moves on a phone and whose text projection matches
the Go evaluator; `density` and `dropped_citations` read from the ledger
against v1 stories of the same age. Rollback: stop the beat's grant (it folds
into its parent as a dormant beat would); v2 documents stay readable.

Claims to enter (CLAUDE.md "precommit, then score") before each landing, each
with a probability and a settle-by date, not entered by this docs-only change:
the reduce-refused share falls after 1b; v2 revisions drop no citations (the
rate for v2 Texture turns is 0); the beat's density figure beats the median v1
story's; the scenario's Go and Exact evaluators agree on the full fixture set.

### 2.10 Failure list first (written before any code, per CLAUDE.md "Proof")

1. A v1 fixture fails to validate as v2, or projects to different `content`.
2. A v2 block carries a style, class, URL or HTML field and is accepted.
3. An `expr` exceeds depth or node bounds, names an unknown param, divides by a
   param whose range includes zero without a guard, or overflows, and the
   evaluators disagree (Go against Exact `derive`).
4. A `scenario` constant has no ref and no `assumption` and is accepted.
5. A `qty` the source does not carry is accepted.
6. A claim restated by a second outlet adds a row instead of a ref.
7. A revision adds words with no new distinct verified claim and is accepted.
8. A citation is dropped by an edit that did not touch its claim.
9. A raw `{{cite ...}}` or a Markdown artifact reaches `content` or a rendered
   text span.
10. An old phone edits nearby and loses, reorders or flattens a v2 block.
11. A block kind the renderer does not know is dropped silently instead of
    shown as its projection.
12. `Check` in the cell passes and the reducer refuses (two validators drifting).
13. A hostile capture string reaches a client as markup, a link or a command.
14. A scenario is shown with a stale `as_of` as if current.
15. The Kobo reader receives a block it cannot draw and shows nothing.
16. A beat's grants exceed its parent's, or a beat holds research's taint.

### 2.11 Risks, what this does not claim, open questions

- **Not claimed:** that typed blocks raise reader value. They remove classes of
  error that the numbers in 1.4 show (dropped citations, retyped prose,
  post-cell refusals) and make inflation harder to express. Whether readers
  prefer them is for the owner and the Autoradio listener signal.
- **Not measured:** the share of Texture output tokens that is the body inside a
  cell literal; the cell compile and runtime error rates (1.1). Slice 1a exists
  to measure them before Slice 3 relies on them.
- **Risk, vocabulary churn:** a closed vocabulary will be wrong; the lock and
  the bump rules make adding a kind a minor change and removing one a major,
  as in deskprotocol.
- **Risk, authoring cost:** a builder surface is more for the model to learn
  than `Write`. The cell stays a Go fragment, the surface is small, and
  `Check` returns the refusal in the same turn; the model's error recovery gets
  cheaper, not dearer.
- **Risk, capacity:** a beat as a run is a worker. With 0 live beats the
  recursion is untested; Slice 3 starts with one.
- **Open question (owner):** claim ledgers show verdicts. Is a public
  `contested` or `unsupported` row acceptable in a published story, or do
  those stay owner-private until resolved?
- **Open question (owner):** is the `scenario` block worth its bound surface in
  the first year, or should Slice 3 ship `claims`, `matrix` and `timeline`
  only? The conservative default is to ship it, behind its bounds, because it
  is the block that distinguishes this from a styled article; the default is
  taken here and can be reversed at no cost before Slice 3.

## 3. Residuals recorded rather than blocked on

- OpenAI's own Intelligent UI post was not retrieved; section 2.1 rests on
  secondary reports.
- The Kobo reader's rendering capabilities beyond text were read from the goal
  file only (Cobalt is outside this repo); T1's fixed layout is a design, not a
  tested fit.
- Node B reads were taken on 2026-12-20; the paper's console keeps about 5
  hours, so the window cannot be extended backwards.

## 4. Proof of this document

Read-only measurement, then the checks in the commit: `scripts/check-entries`,
`scripts/check-doc-standing` and `scripts/check-goal-files`. A docs commit
ships with the next deploy and runs no CI. Nothing here was built, run on a
phone, or deployed.

## 4.5 Addendum (2026-12-21): Unified Texture Reference and Transclusion Types (`texture_ref` / `story_ref` and `BlockTransclusion`)

Owner direction (2026-12-21, triggered while scoping hypertext newspaper
reading on Kobo and auditing why citing, linking, and transcluding existing
Textures remained incomplete): `choir.texture_doc.v2` (`2.0.0`) defines nine
typed editorial blocks (including `BlockClip` for audio/video spans) and seven
inline span kinds (including `SpanRef` for superscript `[n]` citations), but
has **no inline `texture_ref` / `story_ref` link span** and **no typed
`transclusion` block for another Texture or block**. `SourceTarget.Kind`
already admits `"publication_version"`, `"publication_span"`, and
`"texture_span"`, yet `v1` `validateMarks` forbids `link` marks in Autopaper
stories and every golden fixture carries `"transclusions": []`.

The next `choir.texture_doc.v2` lock bump (`internal/texturedoc/v2lock`, major
version bump because closed enums gain values) unifies citing, inline linking,
and transcluding existing Textures over **one pinned reference type**
(`TextureTarget`: `{publication_version_id | doc_id, revision_id,
manifest_hash?, route?, block_id?}` — never a raw arbitrary URL):

1. **Cite (`SpanRef` / `source_ref`, existing):** superscript `[n]` grounding a
   claim in a prior Texture/story. HTML export emits additive
   `data-kind="story|source"` and `data-route="..."` so thin clients (Kobo
   Newspaper Mode), Autoradio, and web immediately offer direct story opens.
2. **Inline Link (`SpanTextureRef`, `kind: "texture_ref"` in `V2SpanKinds`,
   specializing as `story_ref` for published Autopaper stories):** clickable
   prose span inside a `para` (`{kind: "texture_ref", text, target:
   TextureTarget}`) validated against existing publications/Textures so models
   cannot invent arbitrary `href`s or markup. Renders natively in Exact
   (iPhone + Web), Kobo `text_linking`, and HTML export
   (`<a class="texture-story-ref" data-kind="story" data-route="...">`).
3. **Transclude (`BlockTransclusion`, `kind: "transclusion"` in `V2BlockKinds`,
   sibling to `BlockClip`):** embeds a pinned revision or specific `block_id`
   (prose, `claims`, `matrix`, `timeline`, or interactive `scenario`) of
   another Texture (`display_mode: "excerpt" | "card" | "inline_embed"`).
   Transclusion pins an immutable revision and renders a subtle `"newer
   revision available"` indicator whenever the target Texture advances; moving
   the pin forward is itself a Texture revision.

## 5. Appendix: how the numbers were taken

Commands run on Node B were read-only: `journalctl -u go-choir-gateway
--since 2026-12-16 -o cat | grep -E "inference request from|chat
completion|stream complete|inference succeeded|provider call failed"` and `cat`
of the paper VM's `console.log.4` to `console.log` under
`/var/lib/go-choir/vm-state/<paper vm>/`. The aggregation was done locally with
three small Python scripts over those copies (calls by desk and run, tokens by
model, slow-cell durations and error text, Texture turn receipts, queue lines);
the copies were kept in the session scratchpad and not committed. The request
line's regular expression is
`provider=(\S+) model=(\S+) messages=(\d+) tools=(\d+) ... desk=(\S+) run=(\S+)`,
the completion line's
`stop=(\S+) tokens_in=(\d+) tokens_out=(\d+) cached_in=(\d+) ... text_len=(\d+) tool_calls=(\d+)`.
The same lines are what `scripts/status-calls-by-desk` reads. A 5.4 h console
window and a 4.3 day journal are not comparable spans; the table labels say
which is which.

### Sources read

Code: `internal/yaegikernel/{session,cell_normalize,choir}.go`,
`internal/agentcore/{rlm_reduce,wm_newsroom,tools_desk}.go`,
`internal/deskmanifest/{manifest,grants,document_custodian}.go`,
`internal/deskprotocol/doc.go`, `internal/texturedoc/{schema,projection}.go`,
`internal/texturewrite/{grammar,blocks,base,accretion}.go`,
`internal/toolregistry/batch_executor.go`,
`internal/runtimeprompts/overlays/rlm_*.yaml`,
`mobile/AutoradioLab/{texture-body,reader-types}`. Docs: `docs/choir-doctrine.md`
(I16, I18, I20, I26), `docs/design/world-machine-spec-2026-12-10.md` section 3,
`docs/design/ma65-yaegi-go-modules-2026-11-06.md`,
`docs/definitions/choir-sparse-beats-sandbox-reporting-2026-12-19.md`,
`docs/definitions/choir-kobo-thin-client-and-autoradio-2026-12-20.md`,
`docs/problems/autopaper-stories-accrete-without-bound-2026-12-19.md`,
`docs/reference/EXACT.md` and `docs/reference/exact/*`,
`docs/reference/TRACE-RUN.md`.
