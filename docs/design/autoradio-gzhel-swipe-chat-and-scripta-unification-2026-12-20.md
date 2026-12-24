# Autoradio: Gzhel-signaled horizontal surfaces, the simplex menu, the full-screen prompt bar, and Scripta unification (2026-12-20)

Standing: undecided | kind: wanted | settled-by: owner review of this design and the Slice 1 staging proof; owner direction of 2026-12-20 is the authority for the principles, the mechanics below are not yet ruled

> Continued in part by [choir-system-definition-2026-12-24.md](choir-system-definition-2026-12-24.md) §3: the disjoint full-screen chat sheet is replaced by a chat log that extends vertically up above the prompt bar, with cloud-first prompt bar, active context and story-agent targets.

Status: design, not built. Mutation class of this document: green
(rollback: revert). Every slice below states its own mutation class and
rollback. Read-only inspection of `/Users/wiz/Dev/scripta` was used for
grounding; nothing there was modified.

Read with [the phone-app Exact rule](../../AGENTS.md) ("the phone app is
Exact; only voice is native"), [the room protocol
sketch](room-protocol-sketch-2026-12-09.md), [the chat-protocol
report](../research/chat-protocol-2026-12-09/README.md), [the hybrid
handshake spec](hybrid-olm-handshake-spec-2026-12-09.md), [the Autoradio
page design](autoradio-page-2026-11-17.md), [the Autoradio turns
contract](../reference/AUTORADIO-TURNS.md), [the learned document
design](autoradio-learned-document-2026-11-17.md), and [the four-stroke
learning engine](../learning-engine.md).

## 0. The design in one page

1. **Surfaces arrange by their own content logic, and a horizontal axis is
   never hidden.** The universal `PageDeck` card stack is retired. Each
   content surface owns its axes: Radio is a vertical run sheet with a
   horizontal `Up next ↔ Heard` axis; Paper is a horizontal view axis
   (`Front page`, `My edition`, categories) over Kit-composed vertical
   bands; Shows is a horizontal five-view axis over per-view vertical
   lists; Reader has its own article axis within the paper's reading order.
   A `GzhelAxis` ornament in `ornament.contract` announces every horizontal
   axis: it shows which sides have content, is both a drag signal and an
   explicit 44 pt tap action, and never draws a line, box or border.
2. **The mark opens a menu; it is not a Simplex mode.** Tapping `bar-mark`
   opens the navigation/mode menu (`layer == "menu"`, keeping the existing
   launcher test ids), while the native Simplex host keeps its live
   audio/voice mode and receives no tap impulse. `SimplexMode.menu` is no
   longer sent from the app; `simplex.bin` and the math-hop physics are
   unchanged.
3. **The prompt bar unfolds into one full-screen manual/voice chat surface.**
   Focus expands the lens into a full-screen surface over the page with a
   thread, target/mode header, attachments, `/skill-macros`, a dictation
   mic (into the composer) and a live-voice toggle. Two voice modes follow
   Scripta's proven split: `useDictation` writes into the composer and
   never sends; `useVoiceChat` is hands-free with clause-level speech,
   interruption and replacement of a bad turn.
4. **The placeholder is a learned, per-user reprompt that may be empty.**
   The hard-coded `"Ask about this page…"` is deleted. A pure resolver in
   shared Exact picks a reprompt line from the listener's editable notebook
   (`## How I ask`); a server route returns it and records a precommitment
   forecast before exposure; the listener's actual first act settles it;
   a lesson pass revises the notebook line; offline falls back to the last
   accepted cached line for that context, or `""` — never a hard-coded
   string.
5. **The <2B on-device model answers immediately; the Autoradio cloud desk
   loops behind it.** The local model speaks first from phone-held context,
   cancels itself on a transport-only command, and cuts at a sentence
   boundary when the cloud desk's first sentence arrives. The cloud desk
   receives full context, validated queue ops, and may emit one `handoff`
   event to the Texture/desk pipeline for targeted edits or commentary.
6. **One chat surface addresses desks and, where a Matrix host is present,
   human rooms.** `desk:autoradio` uses the existing fast turn path;
   `desk:<slug>` (`@management`, `@research`, `@texture`, …) writes a
   precommitment desk request on the listener's own Choir computer; human
   rooms are Matrix rooms on `matrix-a.choir-ip.com` / `matrix-b.choir-ip.com`
   (stock Tuwunel/Synapse service VMs, hybrid PQ handshake from
   `packages/pqolm` + `packages/matrix-crypto`) and never contain agents or
   bot tags. Scripta becomes a thin client over the same Choir routes;
   durable state lives once: on the Choir computer (desk threads, skills,
   reprompt notebook) or on the Matrix homeservers (human room history),
   never duplicated in Scripta Postgres.

## 1. Grounding: what exists today

Read at this branch: `mobile/AutoradioLab/` (Exact contracts, shared TS),
`mobile/AutoradioKit/` (only voice/audio/models/deck), `mobile/exact-package/`
(interface and native module), `internal/agentcore/api_autoradio*.go`,
`internal/apihandler/routes.go`, `internal/appdesk/`, `nix/services/matrix-*.nix`,
and read-only `/Users/wiz/Dev/scripta`.

### 1.1 Current surfaces in `mobile/AutoradioLab/`

| Surface | Files | Current arrangement (what we are replacing or keeping) |
| --- | --- | --- |
| Page deck / card stack | `pages.contract` (`PageDeck`, `Placard`), `members-stack.contract` (`order`, `px`, `pdrag`, `flying`, `cycleDeck`, `inStack`, `prevAddr`, `nextAddr`, `deckWin`), `pages.ts` (shared open set, recency, 30-page pile, `pagesMirror`), `app.contract` | Full-screen pages stacked as cards; `pan`/`panrelease` on the top card sends it to the bottom of the deck and cycles; pages under the top are `Placard`s; a paper article opened from the front page uses the same swipe as a story-list axis. Global page swipe intercepts other vertical pages (historical `Textures` swipe stall). **Retired:** no card pile, no global page swipe. `pages.ts` open-page set stays as the open/recent registry for the launcher and voice facts. |
| Radio on-air + Broadcast Timeline | `radio.contract` (`RadioPage`, `TransportDeck`, `StageAction`, `liveCaption`), `members-radio.contract` (`queueTab = "next"`, `setQueueTab`, `radioAll`, `whyFor`, `heardOpen`, gestures), `radio-page.ts` / `radio-types.contract` (`RadioPageInfo`, `ahead`, `heard`, `related`, `builtOn`, `videoEmbedUrl`), `radio-model.ts` | One vertical page: masthead, on-air hero stage (title, progress, transport, caption, Take/Open episode footer), Why panel, take flow, Built on, then one card whose header has `ChoiceWord` underline tabs (`radio-tab-next`, `radio-tab-heard`) switched by state `queueTab`, showing either `radio-up-next` (virtualized list, drag reorder, remove, All/Fewer) or `radio-heard` (replay, Mute, Built on disclosure). **Keep** the vertical hero/transport/content order and content logic. **Change** only the timeline's axis from tab taps to `GzhelAxis` + `AxisPager` with `Up next` and `Heard` panes. |
| Paper | `paper.contract` (`PaperPage`, `ViewChip`, `SegmentedTrack`, `secOpen`/`toggleSections`, `Band`, `Story`, `BriefRow`, `FollowRow`), `members-paper.contract` (`paperView`, `pickView`, `paperFocus`), `paper.ts` / `paper-model.ts`, `paper-types.contract` | Vertical page with masthead + `MastheadOrnament`, `SegmentedTrack` of `Front page` / `My edition` words (`paper-views`), a `Sections` toggle opening category chips (`paper-sections`), then Kit-composed bands (`lead`, `colead`, `pair`, `cluster`, `briefs`, `river`, `opinion`) arranged by the layout engine; pull-to-refresh; story opens in Reader and used to swipe through the paper's route list. **Keep** masthead ornament, band layout and `paper.ts` ranking/caching. **Change** views/sections to a single horizontal view axis with `GzhelAxis`; bands remain vertical inside each view. |
| Shows / Podcasts | `podcasts.contract` (`ShowsHomePage` tabs, `shows-tabs` horizontal scroll, `showsTabTo`, `showsTab` branches), `members-shows.contract` (`showsTab = "latest"`, `showsLatestFilter = "all"`, `ytSubFilter`, `ytLink`, `ytSearchPages`, resources gated on `showsTab`), `members-podcasts.contract`, `podcasts.ts` / `podcast-model.ts`, `members-shows` YouTube pages | One page with five tabs (`latest`, `podcasts`, `youtube`, `playlists`, `subscriptions`) in a horizontal scroller `shows-tabs` (`ChoiceWord`), per-tab vertical content and per-tab scroll kept by `PageScroll(id="shows-${showsTab}")`; `Latest` has a word filter (`All / Podcasts / YouTube`); slice 2 made YouTube lists pages (`youtube:list/<id>`) rather than fold-outs. **Keep** each tab's content and per-tab scroll, the Latest filter, and the slice-2 pages. **Change** the five-tab scroller into a `GzhelAxis` + `AxisPager` with five panes. |
| Reader (adjacent axis) | `reader.contract`, `members-reader.contract`, `reader.ts`, `reader-parse.ts`, `mobile/exact-package/interface/reader.json`, `web-page` view | Reader is a page of a story/texture/web page. The old deck gave a paper article horizontal swipe between `pfront.routes` neighbors. **Change** that axis to belong to Reader: an explicit `GzhelAxis` under the header and an `AxisPager` for previous/next article in the current paper view's route list (`paperView`'s routes), prefetched with `readerPrefetchShared`. |
| Chrome: bar / launcher / mark | `bar.contract` (`BarShell`, `bar-mark`, `bar-field`, `bar-mic`, `bar-play`, `aim`, `simplex-view` props), `bar.ts`, `members-bar.contract`, `spine.contract` (`layer`, `toggleLauncher`, `ask`, `sendAsk`, `micTap`), `launcher.contract`, `members-stack.contract`, `members-mark.contract`, `mark.contract`, `ornament.contract` | Glass lens over every page. The mark toggles `layer == "launcher"` and, on iOS, passes `mode="menu"` and `impulse=1` to `simplex-view`. The bar has one input with placeholder derived as `canAsk ? "Ask about this page…" : (opsKnown ? "Open a web address…" : "")`, `bar-mic` hands-free toggle, `bar-send` when typing, `bar-play`. The launcher sheet lists key-page glyphs, search, the page deck order, and More places. **Keep** the lens on every page, explicit controls and `layer`; **change** menu/Simplex decoupling, full-screen chat and learned reprompt. |
| Other tab-switched screens (not in this change) | `mail.contract` mailbox tabs (`mailTab`), `settings.contract` Voice/Models `mdTab`, `files.contract` / `content.contract` `ContentRow`, `onboarding` steps | Same visual language (ChoiceWord / words on the page), outside this design's surfaces. They keep working; if they adopt `AxisPager` later they use the same `axis.contract`. |

### 1.2 Simplex and bar today

- `bar.contract`: `simplexPhase = launchLoading ? "loading" : "docked"`;
  `simplexMode = layer == "launcher" ? "menu" : (voice/audio states ...)`;
  `simplexImpulse = layer == "launcher" ? 1 : 0`; the `bar-mark` button
  `press=toggleLauncher`; `simplex-view` receives `phase`, `mode`,
  `impulse`, `reduceMotion`, `hidden`.
- Native: `SimplexPhysics.swift` defines `SimplexMode { loading, paused,
  playing, listening, thinking, menu }`; `.menu` gives fuel 1.20/sync 0.42,
  dimension target `pausedDimension` (2), menu hinge `π/3` via
  `menuTarget`/`menuAngle`. `SimplexTests.swift` pins the mode dimensions
  (listening 1, paused 2, playing 3, thinking 4), the `menu` rotation gate
  and the 128-byte `simplex.bin` snapshot/CRC. `SimplexMetalHost.swift`
  updates physics from `SimplexViewProps` (`phase`, `mode`, `impulse`,
  `reduceMotion`, `hidden`); any `impulse` change calls `physics.applyTap()`.
- The bar field focus state is `barFocused` (`members-bar.contract`,
  `barFocus`/`barBlur`); typing is `barFocused and ask != ""`; `sendAsk`
  routes URLs via `barUrlOf` to `queueAct("openWeb", ...)` and everything
  else to `choirAsk(text=askText, aim=pg.top)`; signed-out gating goes
  through `gate` (`keyGate` / `consent.contract`). `choirAsk` reaches
  `mobile/AutoradioKit/Sources/AutoradioKit/Choir/AutoradioDesk.swift`.

### 1.3 On-device model and cloud desk today

- **Native voice turn** (`TurnEngine.swift`, `Stages.swift`,
  `Choir/AutoradioDesk.swift`, `Choir/ChoirDesk.swift`, `Choir/ChoirSystem1.swift`,
  `DeskContext.swift`, `LocalAck.swift`, `LocalSpeaker.swift`,
  `HandsFree.swift`, `RetrievalFacts.swift`): a turn starts (a) the cloud
  desk stage (`POST /api/autoradio/turns` or Texture fork/prompt-bar plus
  revision polling), (b) System 1 (`POST /api/system1/judgments`, one call
  with every question; `ChoirSystem1`), and (c) local holder lines from the
  on-device <2B responder (`LlamaLocalModel`, Qwen3-0.6B or chosen
  model, in `AutoradioModels/LlamaSystem1.swift`; immediate lines via
  `LocalSpeaker`). Shared code (`retrieval-run.ts`, `search.ts`,
  `voice-facts.ts`) answers the native ask (`retrievalAsk` source →
  `retrievalAnswer` op) with phone-held passages (front headlines/deks,
  run sheet, open pages, edition topics, pane text). When real desk speech
  arrives, `cutLocal` stops the local stream at a sentence boundary. System
  1 answers can cancel the desk when "nothing was asked".
- **Autoradio cloud desk** (`internal/agentcore/api_autoradio.go`,
  `internal/appdesk/firstparty_prompts/autoradio.md`, `internal/modelpolicy`
  role `autoradio`, pool `autoradio`): one request, one streamed model call
  through `provideriface.TextStreamProvider`, `speech` events per complete
  sentence cut by `internal/speechsplit`. Request body bounds: 256 KB body,
  48 KB `page.text`, 2000 bytes `words`, 8 history lines, optional `heard`,
  `programme`, `queue` (snapshot validated by `internal/autoradioqueue`),
  `candidates` (≤40). Before the call it may run the public paper read
  `GET /internal/platform/published/ask` (`api_autoradio_paper.go`) and
  fences a `From the paper` block. It streams `queue_ops` after speech when
  the model writes them, validates through `autoradioqueue`, and writes two
  tape records (`autoradio-turn-req:<turn_id>` notice and
  `autoradio-turn-rep:<turn_id>` Report). The response reserves a `handoff`
  event ("Slice 1 never sends it"). It has no tools, no cell, no Texture
  document. The programme writer (`api_autoradio_programme.go`) is separate
  and writes stretch segments/claims. Feedback is
  `POST /api/autoradio/feedback` (`api_autoradio_feedback.go`); learning
  read is `GET /api/autoradio/learning`; steering is
  `POST /api/autoradio/steer`.
- **Texture desk handoff today** (`ChoirDesk.swift`): on the first turn on
  a story it posts `POST /api/texture/fork` with words, place in story
  prose, and `source` (publication version id + manifest hash); later turns
  on a document post `POST /api/prompt-bar` with `focus: {app_agent_id:
  "texture", object_ref: doc_id}`; unfocused turns post `/api/prompt-bar`;
  it polls `/api/texture/documents/{id}/stream?format=json&after=` and
  `/api/texture/revisions/{id}`, delivering only `author_kind ==
  "appagent"` revisions above the listener's version. It runs in native
  Swift because the voice engine is there.

### 1.4 Scripta patterns to import (read-only at `/Users/wiz/Dev/scripta`)

These are the proven client patterns this design maps, not necessarily code
we copy.

| Pattern | Scripta files | What is clean and adopted |
| --- | --- | --- |
| Dictation into composer | `frontend/src/app/components/assistant/useDictation.ts`, `useDictation.live.test.ts`, `frontend/src/app/lib/voice/engines.ts` (LiveTranscript `{confirmed, volatile}`, `spliceDictation` in `liveComposer.ts`), `deviceSpeech.ts`, native `mobile/plugins/speech/ios/Sources/MikeSpeechPlugin/{LiveDictation,VoiceAudioEngine}.swift`, Android `LiveDictation.java` | Capture lifecycle only; never inserts or sends; final transcript returns to caller; live partials (`confirmed` + `volatile`) are vocabulary-corrected; caret splice preserves spacing; phone engine (Fluid Speech Mini/Parakeet EOU) vs web; cancel/stop semantics; `transcriptVersion` to consume once. |
| Live hands-free voice | `frontend/src/app/hooks/useVoiceChat.ts`, `frontend/src/app/lib/voice/{voiceEngine.ts,clauses.ts,speakable.ts,speakable,spokenAnswer.ts,spokenPrefix.ts,spokenSteps.ts,speakerCheck.ts}`, `components/assistant/VoiceModePanel.tsx`, `docs/voice-chat-contract.md` | Native engine owns timing (VAD/EOU/Smart Turn/barge-in/played-sample clock); shared conversation layer owns turns, clause cutting (`ClauseCutter`), `SpeakableStream`, barge-in cancel, `continues` replacing a just-sent prompt via a branch, spoken-steps handling, interrupted answer recording (`/chat/:id/messages/:messageId/spoken`), and `voice: true` turn flag. Exactly the split we need for Exact shared logic vs audio/models native. |
| Chat composer and `/slash` macros | `components/assistant/ChatInput.tsx`, `ChatInputPrompt.tsx`, `WorkflowSlashMenu.tsx`, `workflowSlashCommands.ts`, `useChatQueue.ts`, `chatDraft.ts`, backend `modules/workflows/workflows.skills.ts`, `workflows.skillImport.ts`, `workflows.name.ts` | One composer state machine: draft persistence keyed by chat; slash command parsing at start of message; built-ins (`/nr`, `/autocompact`) plus user workflow/skills; file picker + `AddDocumentsModal` + `UploadOverlay` + upload progress/error; model target toggle; voice panel; queued sends while streaming; never sends a failed upload silently. Skills are `SKILL.md` folders with frontmatter, versioned, importable from GitHub/zip, user copies editable and others read-only. |
| Prompt branching tree | backend `modules/chat/chat.branches.ts`, `chat.tree.ts`, frontend `useChatBranchActions.ts`, `BranchNavigator.tsx`, `ChatView.branch.test.tsx` | Append-only tree: every message names `parent_message_id`; editing a prompt inserts a sibling (same parent) without rewriting old rows; each reader has a leaf pointer; `siblings` navigation `‹ 2/3 ›`; regenerate adds a sibling assistant answer; a `continues` replacement edits the stored prompt into a new branch and answers it. |
| Matrix identity bridge | backend `modules/matrix-identity/{service,routes,homeserver,agents,handles,devices,reset,deactivate,store}.ts`, `lib/matrixIdentityConfig.ts`, `docs/matrix-identity.md` | Routes `/matrix/account`, `/matrix/session` (creates account then mints a 60 s EdDSA login token), `/matrix/devices`, `/matrix/devices/:id`, `/matrix/devices/remove-all`, `/matrix/handle`, `/matrix/contacts/resolve`, `/matrix/identity-reset`; no tokens/keys held in browser or relayed; registration via `machinery` shared secret MAC; EdDSA JWT login with `login-jwt-pub` on homeserver; `person` (`p…`) localparts disjoint from `agent` (`a…`) localparts; rate limits/MFA/recent sign-in on destructive actions. **Not adopted:** agent principals in rooms; human rooms are human-only. |
| Hybrid Matrix client/crypto | `packages/pqolm/SPEC.md` & `README.md` (revision 3: `x.olm-mlkem768.v3`, `x.megolm.v1.aes-sha2.olm-mlkem768`, `x.kem`, ML-KEM-768 + X25519/Curve25519 signed prekeys), `packages/matrix-crypto/README.md` (patch series `x-hybrid-olm` on matrix-sdk-crypto + WASM binding; fail-closed: no classical Olm, hybrid rooms only, no key backup/import/export/forwarding/dehydration; trust requires owner cross-signing verified), `packages/chat-crypto/README.md` (`CryptoPort`, JSON rule, driver, worker protocol, owner lock), `frontend/src/app/lib/chat/*` (`client.ts` sync after `receiveSync`, store, crypto worker, matrix transport), `components/directchat/*` (`MessageComposer` @ inert, `RoomView`, verification/identity-change modals), `docs/chat-client.md`, `docs/reports/mission-21-s5-web-client-design-2026-12-12.md` | Text-only human rooms; client is a thin `fetch` Transport around `CryptoPort`; crypto is one owner worker tab behind Web Locks; sync advances only after `receiveSync` + store commit; decrypted content memory-only; no interactive auth on signing keys upload; sign-out destroys device (`logout` then `destroy()`); `MessageComposer` treats `@` as inert text (no mention picker, no bot summon), draft in memory; messages are plain human text. |
| Scripta as Choir client | `backend/src/modules/choir/{choir.service.ts,choir.gateway.ts,choir.connections.ts,choir.handoff.ts,choir.corpus.ts}`, `packages/contracts` | Already has a thin Choir gateway to `/api/files` using a sealed per-user `choir_sk_*` credential and a PKCE handoff linking `choir_user_id` ↔ Scripta user. This is the seed of the thin-client boundary: move desk/chat/skills/Matrix-identity backend state to Choir; Scripta keeps only its account link/credential and UI. |

### 1.5 Matrix service VMs in go-choir today

- `nix/services/matrix-tuwunel.nix` (`matrix-a.choir-ip.com`, node-a, Tuwunel
  1.9.4 + RocksDB, fixed UID/GID 3901, persistent `/var/lib` bind mount,
  `choirService.httpPort = 8008`, secrets read from `/run/choir-secrets/
  login-jwt-pub` and `registration-shared-secret`, `jwtIssuer =
  "chat-identity/node-a"`).
- `nix/services/matrix-synapse.nix` (`matrix-b.choir-ip.com`, node-b,
  Synapse + local PostgreSQL 17, UID/GID 224/71, `httpPort = 8008`,
  `jwtIssuer = "chat-identity/node-b"`).
- `nix/choir-site.nix` declares Caddy vhosts with `/.well-known/matrix/
  {server,client}`, `/_matrix/*` reverse proxy, Synapse admin `403`,
  `404` fallback; `scripts/proofs/matrix-federation.sh` is the proof
  harness. Both SVs are built, **not deployed** per
  `docs/current-architecture.md:143`; no go-choir Matrix identity routes
  exist yet.
- The login signing private key and registration shared secret are not yet
  provisioned in the platform host configuration; the design below names
  the config/handoff points.

## 2. Architecture: one Exact client, one authority per data kind

### 2.1 Ownership and no-duplication rules

| Data | Single authority | Client/local copy | Not a second authority |
| --- | --- | --- | --- |
| Accounts, passkeys, computers | Choir platform auth/proxy + computer credentials | Exact secret store (`choir.key`, `choir.key-id`, `choir.computer-id`) | Scripta GoTrue users after migration; Scripta `choir_identity_links` is only a migration link |
| Desk turns and threads | Listener's Choir computer (`internal/agentcore`, tape commitment/Report records keyed by `thread_id`) | In-memory decrypted text; `chat-leaves.json` (per-device leaf cursor); drafts | Scripta `chat_*` tables / agent loop / connectors |
| Autoradio run sheet & queue | Choir computer `autoradio` desk records + phone's run sheet store (`runsheet-model.ts`) | `app:/data/runsheet.json`, `listening.json` | A second queue in chat/Matrix |
| Texture documents/revisions | `internal/textureowner` / `internal/autoputer` files | Reader cache; open page set | Native `ChoirDeskStage` document state once moved to shared |
| Skill macros / skills | Choir computer's skills store (repo `RUNTIME_SKILLS_ROOT` + owner's `/skills` in computer files) | cached list per account for picker/offline | Scripta `workflows`/`skills` Postgres rows |
| Reprompt policy | Owner's notebook Texture document (`## How I ask`) + tape forecast/outcome ledger | last resolved profile/cache per account | Hidden profile table or model-side dossier |
| Human room history & keys | Matrix homeservers `matrix-a`/`matrix-b` (ciphertext), keys on people's devices | decrypted messages memory-only; crypto store on device (IndexedDB/Keychain) | Choir computer or Scripta Postgres storing plaintext/ciphertext |
| Matrix account mapping | Choir platform `matrix_accounts`/`matrix_handles` (localpart/user id/state only) | none | Scripta `matrix_accounts` duplicate; no access tokens or keys on platform |

### 2.2 Layer map

```
 Exact shared code (mobile/AutoradioLab/*.contract + *.ts)
   surfaces: axis.contract, radio/paper/podcasts/reader contracts
   chat: chat.contract, chat.ts, composer.ts, chat-targets.ts,
         chat-tree.ts, voice-pipeline.ts, skill-macros.ts, reprompt.ts
   rules: pure functions, state machines, SSE/JSON clients via api.ts
        │ (narrow facts/ops only; no logic native)
        ▼
 Native (AutoradioKit, ONLY audio/mic/on-device models + deck + Simplex GPU)
   voice: AVAudioEngine/session, speech in/out, VAD/EOU/Smart Turn,
          Qwen3-0.6B/System 1/local responder, speaker profile,
          local speaker, TakeSession
   deck: playback queue/AVPlayer/lock-screen/Media3
   simplex: CAMetalLayer/CADisplayLink/simplex.bin
        │ Exact shared client calls Choir computer over HTTPS
        ▼
 Choir computer (per listener) — internal/agentcore, textureowner,
 autoputer files, tape, skills, reprompt notebook, programme
   POST /api/autoradio/turns (existing fast desk, extended additively)
   POST /api/chat/turns      (target router: autoradio + desks)
   GET/POST /api/chat/threads*
   GET  /api/chat/targets
   GET/POST /api/skills*
   GET/POST /api/autoradio/reprompt*
   existing /api/texture/fork, /api/prompt-bar, /api/files, /api/autoradio/*
        │                                   │
        │ (only desk/thread/skill/profile)  │ (human rooms ONLY via client)
        ▼                                   ▼
 Choir platform (proxy)                   Matrix homeservers (SVs)
   /api/platform/matrix/*: identity         matrix-a.choir-ip.com (Tuwunel)
   mapping, devices, handles, contacts,     matrix-b.choir-ip.com (Synapse)
   login JWT minting, account close         federation over .well-known /_matrix
   internal/proxy/matrix_identity.go        Hybrid Olm/Megolm rooms only
```

### 2.3 Native boundary (zero-regression guard)

The rule is `AGENTS.md` Product + `scripts/check-autoradio-native-boundary`:
only audio/mic/on-device models (plus the existing listed deck, Simplex GPU
host and platform seams) are native; all pages, chat, re-prompt, addressing,
Matrix client protocol logic and voice orchestration are shared Exact.

- **No new non-voice native file, line or interface name** may be added by
  any slice. Existing interface names `barFacts`, `conversationEntries`,
  `retrievalAsk`, `choirAsk`, `choirHandsFreeToggle`, `choirTalkCancel`,
  `radio*`/`queue*`/`deck*`, and the listed `voice*` wildcard are reused;
  `Simplex` receives only contract props.
- Moving voice orchestration out of `TurnEngine.swift` / `Choir/AutoradioDesk.swift`
  / `Choir/ChoirDesk.swift` / `Choir/ChoirSystem1.swift` shrinks the listed
  voice files; delete the line in `scripts/autoradio-native-voice-list.txt`
  only when the file is deleted, and never raise
  `scripts/autoradio-native-ceiling.txt` (it only falls via `--update` when
  non-voice native code is deleted).
- Contract changes are built by `bun exact.mjs contract build app.contract`
  on both Exact 2 and Exact 3 checkouts; `mobile/exact-package/exact.json`
  and `interface/*.json` are regenerated by `mobile/scripts/sync-exact-package.sh`,
  never hand-edited. Shared code stays within Exact's turn/CPU budgets
  (`app.json` placement remains `main`; yield with `scheduler.yield()` in
  potentially long loops, as `retrieval-run.ts` does).

## 3. Multi-dimensional content and Gzhel-signaled horizontal swipe

### 3.1 Surface grammar and retirement of the card stack

Every screen declares its axes. A vertical page scroll belongs to the page
or pane; a horizontal axis exists **only if** a `GzhelAxis` seam is drawn
for it. There is no global page-swipe and no stacked card pile.

- **Retire `PageDeck`:** in `pages.contract`, delete `Placard`,
  `page-deck` pan handlers, the `deck-slot-*` stack and `translate/scale/
  rotate` transforms. Render the active page with a keyed one-child
  transition:

  ```
  for g in [pg.top] key=g
    column position="absolute" inset=0
      animation=(th.reducedMotion ? "none" : `pageIn ${th.motionEnterMs}ms ... both`)
      -exact-exit-animation=(th.reducedMotion ? "none" : `pageOut ${th.motionFastMs}ms ... both`)
      PageFrame(address=g)
  ```

  Reuse `transitions.contract` durations/keyframes; no new timer.
- **`members-stack.contract` becomes navigation, not a deck:** keep
  `order` (rename comment/UI wording to "open pages, recent first"; it is
  the launcher order), `stackAddrs`, `stackCount`, `topAddr` (now derived
  from `pg.top` with fallback `order[0]`), `frontName`, `frontKind`,
  `openPage`, `focusPage`, `closePage`, `awaiting` file-resolution flow,
  `reconcileTop` / `syncTop`. Delete `px`, `pdrag`, `flying`, `flyDir`,
  `curIdx`, `inStack`, `prevAddr`, `nextAddr`, `prevTitle`, `nextTitle`,
  `belowAddr`, `deckWin`, `warmKey`, `warmNeighbours`, `warmStack`,
  `pxAbs`, `prog`, `pageDrag`, `pageRelease`, `flyEnd`, `cycleDeck`.
  `pages.ts` keeps `PAGES_FILE`, `LIMIT` (30 open unpinned pages), recency,
  sign-out wipe, `pagesMirror` and `pageRequest` unchanged; update comments
  and `launcher.contract` heading "In the deck, top first" → "Open pages,
  recent first" (keep `launcher-open-*` / `launcher-close-*` test ids and
  `place-*` glyphs). No horizontal pan handler exists on the page host.
- **Launcher (`launcher.contract`)**: stays a sheet above the bar; with
  `layer == "menu"` the mark opens it (see §4). The existing 3×3 key-page
  glyphs, search, open pages and More rows are the navigation menu; a new
  **Mode** band lists `Manual chat`, `Live voice`, `Radio`, `Rooms`
  (test ids `menu-mode-manual`, `menu-mode-voice`, `menu-mode-radio`,
  `menu-mode-rooms`). `Rooms` is shown only when the host has a
  `RoomClientPort`; menu rows are explicit actions, never hidden gestures.

### 3.2 `GzhelAxis`: the separator's visual and interaction grammar

Add `GzhelAxis` to `mobile/AutoradioLab/ornament.contract` (pure Exact SVG,
theme tokens `th.accent` and `th.accent2` only, respecting
`th.reducedMotion`; zero lines, boxes, borders, `th.rule`, or `height=1`
boxes — the RT7 test in `rothko-typography.test.ts` is extended to it).

**Visual:**

- A 44 pt high centered row: optional directional caption word at each side
  (`fontLabel`, caption-2, letter-spacing 0.8, no box) and between them a
  `72×20` SVG seam.
- SVG grammar:
  - central four-petal/diamond rosette derived from `CeramicOrnament`:
    center diamond `M36 4 L40.5 10 L36 16 L31.5 10 Z` (`th.accent`), four
    petals as short curved `path`s (`th.accent`/`th.accent2`), central dot
    `circle r=1.2` (`th.accent2`);
  - left wing and right wing, each a petal `path` (`th.accent2`, opacity
    0.68 at rest when available, 0.22 when no content that side) plus a
    terminal dot `circle r=1.6` (`th.accent` when available, `th.accent2`
    opacity 0.25 when unavailable);
  - **no line elements, no `<line>`, no `stroke` spanning the row, no box.**
  - `mode="reveal"`: available sides show full petals/dots; the active side
    (direction of the next pane) gets its wing translated outward by
    `progress * 6px` and the center diamond scaled `1 + 0.08*progress` while
    dragging (all `transition="none"` during drag, spring/ease on release;
    static under `th.reducedMotion`). `progress = min(1, |dx| / (vp.width *
    0.30))`.
  - `mode="respond"`: only the responding side's wing extends; `progress`
    is `min(1, |dx| / 72)` and on threshold the wing gives one pulse toward
    the action then springs back; a tap triggers the same action once.
  - `leftLabel` / `rightLabel` are the destination names (e.g. `Heard ·
    4`, `Up next · 3` for Radio; `My edition`, `World` for Paper; `Latest`,
    `Podcasts` etc. for Shows; `Previous story`, `Next story` for Reader).
    The current side's caption is `th.fg`/600, the other `th.muted`; no
    underline/tab mark.
- **Interaction:** `GzhelAxis` itself has two 44 pt tap zones
  (`testId="<id>-axis-prev"` and `"<id>-axis-next"`), each a `button
  appearance="none"` with `aria-label` "Go to <label>" and
  `disabled`/absent when that side has no content. The ornament is
  `aria-hidden="true"`; the buttons are the accessible path. Screen reader
  gets destination labels; the axis also announces its state via a polite
  row label (not live spam).
- **Why it is not a hidden gesture:** a pan is bound only to the
  `AxisPager` viewport that renders a `GzhelAxis`; if no neighbor exists on
  either side, the pan handler is `none` and the seam draws a static
  rosette (or is omitted for non-paged content). Text inside panes does not
  initiate horizontal navigation except through the declared pager.

### 3.3 `AxisPager` mechanics in Exact

New file `mobile/AutoradioLab/axis.contract` (pure Contract functions and
component) plus `mobile/AutoradioLab/axis.test.contract` (Exact web test
driver). No TypeScript twin.

- Structure: `component GzhelAxis` (in `ornament.contract`, visual + tap
  actions) and `component AxisView` (the clipped track):
  - `Viewport` props: `testId`, `index`, `count`, `dx`, `axisPan`,
    `axisRelease`, `touchable` (bool, false when `count <= 1`), `height`
    (number or `flex` via parent), `axisLocked`.
  - Track `row` has `width=(count*100)%`? Exact layout arithmetic: render
    each pane in a `column width="100%"` inside a `row width=(count * 100)%
    translateX=...` or easier `row` with `width="100%"` and each pane
    `width="100%" flex-shrink=0` inside `row width=(count * 100)%`; compute
    translate `-index * vp.width + dx` in px. Use
    `transition=(panning ? "none" : `translate ${spring}`)` where
    `spring = -exact-spring(260, 26, 1)` (theme tokens `th.springStiffness`,
    `th.springDamping`, `th.springMass` via `fn` string; reduced motion
    "none").
  - `pan=axisPan panrelease=axisRelease touch-action="pan-y"` on the
    viewport. `axisPan(dx, dy)` accumulates only after horizontal lock:
    `if not axisLocked and (abs(dx) > 8 or abs(dy) > 8)` then lock to
    horizontal only if `abs(dx) > abs(dy)`; vertical deltas are ignored and
    left to the page scroll (`pan-y`); if locked horizontal, `dx = baseDx +
    dx`; rubber-band resistance 0.35 when the direction has no neighbor;
    clamp `|dx| <= vp.width`.
  - `axisRelease(vx, vy)` commits to `index ± 1` when `|dx| > 0.30 *
    vp.width` or `|vx| > 650` and a neighbor exists; otherwise returns to
    `index`. On commit set `index = next`, `dx = 0`; the same `translate`
    springs continuously to the new pane (no after-timer, no flying card).
  - **Height:** when `height` is numeric, the viewport sets `height` with
    `transition="height 200ms ease"` (reduced motion none). Height is
    computed in shared data (never measured natively): e.g. `radio-page.ts`
    adds `nextHeight` and `heardHeight` to `RadioPageInfo`, derived from
    rows (`next`: `shownRows.length * 64 + 8`; `heard`: sum of row base 52 +
    conditional action rows 44 each + 8 gap; plus expanded `builtOn` rows
    44 each). Parent passes `height=(index == 0 ? rp.nextHeight :
    rp.heardHeight)`. Full-height surfaces (Shows, Reader) use flex/100%
    height instead of numeric.
  - **Nested rule:** only one horizontally paging `AxisPager` may own a
    pointer region; inside a pane, lists scroll vertically only. No
    horizontal `scroll overflow-x="auto"` tab rows remain on surfaces that
    adopt `AxisPager`.
- **Data-source rule:** `AxisPager` receives labels/count/content as props
  from the page; it stores nothing itself. State stays in each `members-*`
  contract (`radioAxis`, `paperAxis`, `showsAxis`, `readerAxis`) so the
  data sources (`paperFront`, `podcastLatest`, `youtube*`) continue to read
  the same shared page states. Keep existing state names as derived aliases
  where tests/launcher depend on them: `paperView` becomes the view id at
  `paperAxis`; `showsTab` becomes the tab at `showsAxis`; `queueTab`
  disappears (Radio uses its own axis state).
- **Reduced motion:** no spring/transition or wing progress animation;
  state changes in one commit; seam still shows direction and tap buttons.
- **RTL/localisation:** axis direction is logical (previous/next from
  labels), no hard-coded left/right text; layout is physical LTR for now.

### 3.4 Per-surface exact mapping

#### Radio: `Up next ↔ Heard`

- `members-radio.contract`: replace `state queueTab = "next"` /
  `setQueueTab` with:
  - `state radioAxis = 0` (`0 = Up next`, `1 = Heard`);
  - `state radioAxisDx = 0`, `state radioAxisDragging = false`,
    `state radioAxisLocked = false`;
  - actions `radioAxisPan(dx, dy)`, `radioAxisRelease(vx, vy)`,
    `radioAxisJump(index)`.
- `radio.contract`: delete the header `row` containing the two
  `ChoiceWord`s `radio-tab-next` / `radio-tab-heard`. Render one
  `GzhelAxis` with `testId="radio-axis"`:
  - left/right captions from `rp.ahead.length` / `rp.heard.length`
    (`Up next · N`, `Heard · N`; when zero: `Up next`, `Heard`);
  - `index=radioAxis`, `count=2`, `dx=radioAxisDx`, `progress`, actions
    wired; `height` from `rp.nextHeight` / `rp.heardHeight`;
  - below it the `AxisView` track with two panes:
    - pane 0 (`testId="radio-up-next"`): keeps `rp.notice`, empty note,
      virtualized/list rows `radio-next-<n>`, `radio-next-play-<n>`,
      `radio-next-remove-<n>` (visible remove button retained; Exact 2/3
      swipe spelling conflict is avoided), drag grip `radio-next-grip-<n>`,
      `radio-next-all` All/Fewer, `radio-next-writing`; `radioAll` opens
      full list in place.
    - pane 1 (`testId="radio-heard"`): keeps empty line, replay rows
      `radio-heard-<n>`, Mute buttons `radio-heard-mute-<n>`, Built on
      disclosure `radio-heard-built-<n>` / `radio-heard-builton-<n>-<m>`
      and `heardOpen`.
  - no tab role (`role="tab"` removed); seam buttons carry jump actions
    with test ids `radio-axis-prev` / `radio-axis-next`. Both panes always
    exist, so both directions are always available (even an empty Heard
    pane shows "Nothing heard yet."). Labels show counts (`Up next · N`,
    `Heard · N`, or the bare name when zero).
  - Keep the rest of the page unchanged: on-air hero, transport, speed
    drawer, Why, take flow, Built on, CeramicOrnament breaks, related,
    notebook, Takes.
- `radio-page.ts` / `radio-types.contract`: add `nextHeight` and
  `heardHeight` plain numbers (derived from rows as in §3.3; test them in
  `radio-page.test.ts`). No native or fetch change.

#### Paper: Front page / My edition / categories

- `paper.contract`: delete `ViewChip`, `SegmentedTrack`, `secOpen` /
  `toggleSections`, `paper-sections-toggle`, `paper-sections`, and the
  `Sections · ...` heading line. Under the masthead (`MastheadOrnament`)
  render `GzhelAxis` (`testId="paper-axis"`, labels of adjacent views) and
  one `AxisView` over the view list `[front, mine, ...pfront.sections ids]`.
  Each pane is a vertical `scroll` with `testId="paper-scroll"` (only the
  active pane mounted for real; neighbors may show their label/skeleton
  while loading, not stale data) containing the unchanged Kit `Band`
  rendering (`paper-band-*`, `paper-story-*`, `paper-play-*`,
  `paper-queue-*`, `paper-mine-*`, `paper-edit-edition`,
  `paper-choose-topics`, `paper-status`, signed-out card, etc.).
  `paper-view` data/test ids: keep the ids `paper-section-<id>` on the
  active pane's accessible heading/landmark or on seam jump buttons so
  navigation tests can still address them; add `paper-axis-prev`/`next`.
- `members-paper.contract`:
  - keep `paperView` as the current view id and `pickView(v)`; add
    `state paperAxis = 0`, `paperAxisPan/Release/Jump` that map index to
    view id via a pure helper list (`paperViewIds` derived from `pfront`
    `front, mine, sections`). `pickView(v)` becomes `paperAxisJump(index)`
    plus updating `paperView`; all existing `pfront` resource args keep
    working.
  - Memoized `paper.ts` already caches the front per view; to make a swipe
    reveal real neighbor bands, add neighbor prefetch resources for
    `prevView`/`nextView` (same `paperFront` source, coalesced) or keep
    neighbor as its label/skeleton on drag and load on release; the Slice 1
    implementation chooses neighbor label/skeleton during drag and real
    content after `paperView` updates (no double fetch complexity). This is
    a content reveal, not a card stack; `paper.ts` network and cache
    semantics are unchanged.
- `members-stack.contract` no longer derives `inStack`, `prevAddr`,
  `nextAddr`; `pfront.routes` is still the reading order for Reader's own
  axis.

#### Shows: five views

- `podcasts.contract` (`ShowsHomePage` / `ShowsTabs`): delete the
  horizontal `scroll id="shows-tabs" overflow-x="auto"` and the five
  `ChoiceWord` tab buttons (`shows-tab-<name>`). Render one `GzhelAxis`
  (`testId="shows-axis"`, labels `Latest`, `Podcasts`, `YouTube`,
  `Playlists`, `Subscriptions`) and `AxisView` with five full-height panes
  (`testId="shows-pane-<name>"`); each pane owns its vertical scroll
  (`font` etc. unchanged). The active pane reads existing subcomponents:
  `ShowsLatestTab`, `ShowsPodcastsTab`, `ShowsYoutubeTab`,
  `ShowsPlaylistsTab`, `ShowsSubscriptionsTab`; keep the Latest filter
  (`shows-latest-filter`, `All/Podcasts/YouTube` words) as an in-pane
  vertical row (not another swipe axis), and keep YouTube sub-filter,
  link/submit, pages `youtube:list/<id>`, video rows, play/queue notes.
- `members-shows.contract`: replace `showsTab` state with `state showsAxis
  = 0`, plus `showsAxisPan/Release/Jump`; keep `showsTab` as a derived
  label string from axis so existing resources/keys keep working
  (`derive showsTab = showsViewIds[showsAxis]` — if resources require
  string state in args, keep `showsTab` as the stored id updated by jump
  and derive `showsAxis` from its index; either way there is one source of
  truth, `showsTab`). Preserve `showsLatestFilter`, `yt*` state,
  `ytAccountEpoch`, pause/notes and slice-2 pages. The active pane's scroll
  id stays `shows-${showsTab}` so per-tab scroll is preserved.
- `members-podcasts.contract`: resources already gate on `showsTab`; no
  logic change beyond the axis state source. Update `podcasts.test.contract`
  / `podcasts.test.ts` to drive `shows-axis-next`/`prev` and `showsAxisJump`
  instead of `shows-tab-*`.

#### Reader: article axis within the current view

- `members-reader.contract` / `reader.contract`: add `readerAxis` state and
  pan/release/jump actions; list is the current view's routes
  (`pfront.routes`) when the address is a `pub:` story; a non-paper page
  has no axis (`GzhelAxis` not rendered). Place `GzhelAxis` under the
  reader header (`testId="reader-axis"`) with adjacent story titles (up to
  24 chars, one line) and tap zones. Horizontal drag on the reader body
  wraps only the story content in an `AxisView`; vertical reading scroll
  stays inside each pane. Commit calls `openPage(route, title)` (and adds
  recent) without closing the previous page — the paper's reading list is
  the axis, not a card deck. Prefetch neighbors with `readerPrefetchShared`
  as today. Keep `web-page` embedded view untouched (no swipe hijack over
  web content; `web-page` is a platform view with its own scrolling).

#### List of test ids removed/added

- Removed: `radio-tab-next`, `radio-tab-heard`, `paper-views` (if no other
  view pair remains), `paper-sections-toggle`, `paper-sections`,
  `shows-tabs`, `shows-tab-<name>`, `page-deck`, `deck-slot-*`,
  `page-placard-*`.
- Added: `radio-axis`, `radio-axis-prev`, `radio-axis-next`, `paper-axis`,
  `paper-axis-prev`, `paper-axis-next`, `shows-axis`, `shows-axis-prev`,
  `shows-axis-next`, `shows-pane-<name>`, `reader-axis`,
  `reader-axis-prev`, `reader-axis-next`.
- Existing test ids kept: `radio-next-list`, `radio-next-<n>`, `radio-heard`,
  `paper-scroll`, `paper-band-*`, `paper-story-*`, `radio-page`,
  `shows-latest-*`, `launcher-*`, `bar-*`, etc.

### 3.5 Tests and guards for Slice 1

- `axis.test.contract` (Exact web test): lock threshold, rubber-band with
  no neighbor, velocity commit, vertical drag ignored (`axisLocked` false),
  reduced-motion no transition, tap jump idempotent at boundary.
- `ornament.contract` / `rothko-typography.test.ts`: extend RT7 to
  `GzhelAxis`: SVG paths/circles only, only `th.accent`/`th.accent2`
  (plus `th.fg`/`th.muted` only on adjacent caption `text`, not inside
  SVG), no `box`, no `th.rule`, no `height=1`, no border; `reducedMotion`
  disables animation.
- `contract-design-rules.test.ts` / `contract-typography-rules.test.ts`:
  no capsules/outlines added; no `primary=true` outside flow pages.
- `radio-page.test.ts` / `radio.test.ts`: pane heights, label counts,
  Up next / Heard content kept, seam jump and pan/release state transitions;
  remove assertions on `queueTab` tab taps.
- `paper.test.ts` / `paper.test.contract`: view axis jump maps to
  `paperView`; sections list from `pfront.sections`; masthead and bands
  unchanged; refresh/reload binding stays on active pane.
- `podcasts.test.ts` / `podcasts.test.contract`: five panes, per-tab
  scroll id, Latest filter, YouTube state not lost when axis moves.
- `pages.perf.test` / `build2-perf.test.ts`: `PageDeck` removal reduces
  contract/native bridge cost; no `pan` on root; `pages.ts` recency tests
  pass; `glass-spacing.test.ts` still sees `BarClear` and safe area on
  every pane page.
- Native boundary: zero changes in `.swift`/`.kt` for Slice 1; run
  `python3 -I scripts/check-autoradio-native-boundary` — counts equal
  ceiling (files 30, lines 2760, names 12 at this branch; lower only if a
  deletion lands).
- Simulator proof: a `tour-axis` driver step (tap `radio-axis-next`,
  drag left from radio card, tap `paper-axis-next`, tap
  `shows-axis-next`, confirm `simplex-view` props do not contain
  `mode="menu"` when `layer=="launcher"`), run via the lead's one build
  lock; the old `proof-real.sh` deck swipe steps are updated.

## 4. Simplex = menu; prompt bar = full-screen manual-mode chat surface

### 4.1 Decoupling Simplex from the menu

**Problem in today's contract:** `bar.contract` derives
`simplexMode = layer == "launcher" ? "menu" : ...` and `simplexImpulse =
layer == "launcher" ? 1 : 0`. Opening the menu therefore changes Simplex's
physics mode (dimension target from live 1–4 to 2, menu hinge `π/3`, fuel
sync) and sends a tap impulse; closing it reverses the jump. That disturbs
the continuous math-hop visual simply because a sheet opened.

**Change (Exact only):**

- `bar.contract`:
  - `simplexMode` is always the live app/audio/voice state:
    `launchLoading ? "loading"` is already handled by `simplexPhase`; mode
    is `st ? "thinking" : (micOn or heardNow or st=="listening" or
    st=="talking" ? "listening" : (isPlaying ? "playing" : "paused"))`
    (no `layer` branch, no `"menu"`).
  - `simplexImpulse = 0` (no synthetic tap from menu open/close). If a
    future gesture genuinely needs a tap pulse it is a separate voice/audio
    signal, never `layer`.
  - `simplexHidden = authOpen or gate != ""` stays; opening the menu does
    not hide/freeze/reset the native host.
  - `bar-mark` still `press=toggleLauncher`; aria-label reads
    "Open the menu" / "Close the menu" (menu includes navigation + modes).
- Native (`SimplexPhysics.swift`, `SimplexTests.swift`): keep the `.menu`
  enum case and its decode branch for backward compatibility with any
  saved/test props and `SimplexMode.from("menu")`; it is simply no longer
  emitted by the app. No `simplex.bin` format change. Add a Swift test that
  publishing a props change from `mode="playing"` to `mode="playing"` with
  `impulse=0` does not call `applyTap()` and keeps mode/dimension; existing
  tests S12 and snapshot codec unchanged. Do not add any Swift file.
- Menu (`launcher.contract` + `spine.contract`): `toggleLauncher` sets
  `layer = layer == "launcher" ? "" : "launcher"`; the menu sheet is the
  existing `Layer` (`launcher-layer`) with:
  1. **Navigate:** key-page glyph tray, search, open pages list, More.
  2. **Mode:** four explicit rows (`menu-mode-manual`, `menu-mode-voice`,
     `menu-mode-radio`, `menu-mode-rooms`):
     - `Manual chat` sets `layer="chat"` and focuses the bar input (opens
       full-screen chat surface, §4.2);
     - `Live voice` toggles hands-free through the existing signed-in /
       mic-gate path (`micTap` rules) and opens the chat surface in live
       mode;
     - `Radio` closes the menu and `openPage("radio:", "Autoradio")`;
     - `Rooms` opens the chat surface in Rooms mode when a Matrix host is
       available, otherwise shows one plain line that rooms are on the web
       client today (named residual, no fake disabled switch).
  3. **Target** quick picker (desks list from `/api/chat/targets`, see
     §5.3): selecting a desk sets the chat target and opens manual mode.
- Tests: `bar.test.contract` / `bar-url.test.contract` assert
  `simplexMode` is invariant across `layer` values and `simplexImpulse==0`
  always; `exact-facts.test.ts` / contract scan sees no `"menu"` string
  literal passed to `simplex-view`; `SimplexTests.swift` new case;
  `SimplexMetalHost` test mailbox props reflect only live state.

### 4.2 Full-screen chat surface

**States and layout:**

- Extend `spine.contract` layer values: `""` (page), `"launcher"` (menu
  sheet), `"chat"` (full-screen chat surface). (Superseded 2026-12-21: `barFocus` no longer opens the chat; it grows the lens upward with a tools strip and only Expand opens it, see `docs/changes/2026-12-21-autoradio-compact-chat-bar.md`.) `barFocus` on `bar-field`
  sets `layer = "chat"` when signed-in/asked (signed-out focus still opens
  the existing sign-in gate sheet, preserving `keyGate` behavior); focusing
  does not send anything. `hideLayer`/`chatClose` collapses to the page;
  blur with an empty draft may collapse (explicit close always present;
  nothing hidden is required).
- New `chat.contract`, `chat-types.contract`, `members-chat.contract`,
  `chat.ts`:
  - `ChatSurface` is mounted above the current page and **behind/around
    the unchanged persistent lens** (the bar is always visible and usable,
    owner ruling 22). It fills the viewport from the top safe area to the
    bar and keeps the active page mounted (on `layer="chat"`) underneath;
    manual chat does not pause the radio unless the listener presses pause.
    Live voice lowers/pauses radio through existing `choirHandsFreeToggle`
    + yield state.
  - Header row (inside the surface, 44 pt controls): back/collapse
    (`chat-close`), title/target button (`chat-target`, opens target menu
    §5.3), mode label (`Manual` / `Live voice` / `Rooms`), and status line
    (desk online/working/offline, or room encryption state
    `Hybrid encrypted` with no "post-quantum" claim until audit). No
    pills/capsules; words with accent state.
  - Thread list (`chat-thread`): vertical scroll of turns
    (`chat-turn-<n>`), listener message, streaming desk text, work/status
    rows (`chat-status-*`), attached files/citations, error/retry row
    (`chat-retry`), artifact/Texture revision card (`chat-artifact-*`),
    branch navigator `‹ 2/3 ›` (`chat-branch-prev` / `chat-branch-next`)
    for desk threads. Newest at bottom, auto-scroll unless user scrolled
    up.
  - Composer in the bar/lens: existing `bar-field` input state `ask`
    remains the draft (one state machine, no duplicate field). Above the
    input inside the lens, when expanded: attachment chips row
    (`chat-attachment-<n>` with remove), active macro chip
    (`chat-macro`), dictation status / live partial line (`chat-dictation`),
    dictation button (`chat-dictate`), send button (`bar-send` bound to
    `sendAsk`, which routes chat sends, URL opens and macro expansion), and
    the existing live-voice toggle (`bar-mic`).
  - Enter/send behavior: `sendAsk` in manual chat sends through the target
    router (`chatSend` action in `members-chat.contract`), clears the
    draft to `""` only when accepted, retains it on gate/refusal with the
    reason; `typing` is still `barFocused and ask != ""` for the collapsed
    bar and chat input.
  - Draft persistence per thread/target (`app:/data/chat-drafts.json`,
    bounded 20, in-memory + Exact storage; never stored for rooms — room
    draft stays in memory per Scripta `MessageComposer` rule), wiped on
    sign-out in `account.ts` wipe list.
  - Attachment picker reuses the Files page's system picker pattern
    (`showPicker("chat-pick")`, input `type="file"`
    `testId="chat-pick-input"`; picked copy lands under
    `app:/tmp/picked/<name>`). On pick:
    1. upload/import through the existing computer Files client:
       `fileUpload({from, name, dir:"/uploads/chat/<turn_id>"}, storage)`
       in `files.ts` (already writes `PUT /api/files/{path}` and records
       recents);
    2. for documents needing Texture reading (PDF/ebook/text) call
       `fileResolve`/`fileTexture` (`POST /api/texture/files/open`) and
       attach `{kind:"texture", doc_id, title}`; otherwise attach
       `{kind:"file", path:"/uploads/chat/<turn_id>/<name>", title}`;
    3. cap 8 attachments per turn and 48 KB total text the server reads
       per attachment (bounds on stranger input, not a model limit);
       failed uploads show the existing Files error words and never send
       a missing file.
  - Room/file note: human rooms are text-only in this design; the
    attachment picker is not offered in Rooms mode (no plaintext media
    upload into encrypted rooms until encrypted attachments exist).

### 4.3 `/skill-macros` (skill macros)

**Macro source of truth (computer-owned):**

- Repo skills already read by `internal/agentcore/skill_context.go` from
  `RUNTIME_SKILLS_ROOT` (`SKILL.md` folders). Add owner macros as the same
  `SKILL.md` format under the listener's computer files:
  `/skills/macros/<slug>/SKILL.md` (frontmatter `name`, `description`,
  optional `target: desk:<slug>`, optional `args: required|optional`,
  body prompt), editable through Files/reader like any text file; no
  per-macro database.
- New Go package `internal/skillmacro`:
  - `List(root, files)` merges repo skills (read-only, `source:
    "repo"`) and owner macros (`source: "owner"`, from Files store /
    uploaded folder), validates slug `^[a-z][a-z0-9_-]{0,39}$`, title 1..80
    bytes, description ≤ 200 bytes, body ≤ 8 KB, rejects secrets-shaped
    content with the existing prompt-secret scan, and never executes code.
  - `Resolve(slug, args)` returns the macro record + bounded args; server
    uses it at turn time, so a macro name alone never sends untrusted local
    text.
  - `POST /api/skills` saves/updates an owner macro (owner-authenticated,
    writes `/skills/macros/<slug>/SKILL.md` atomically under the files
    custodian; 409 on slug conflict with repo skill); `GET /api/skills`
    returns `{skills:[{slug,name,description,source,target,args}],
    revision}`; `POST /api/skills/import` accepts `SKILL.md` text or a
    small zip manifest (Scripta `workflows.skillImport` shape, bounded
    32 KB text/1 MB zip, no path traversal) and saves under the owner's
    slugs. Routes registered in `internal/apihandler/routes.go` beside
    `/api/autoradio/turns`; tests in `internal/skillmacro/*_test.go` and
    `internal/agentcore/api_skills_test.go`.
- Shared Exact `skill-macros.ts`:
  - `parseMacro(text)` finds a leading `/` token matching
    `^/([a-z][a-z0-9_-]{0,39})(?:\s+([\s\S]*))?$` at the start of the
    message (same rule as Scripta `slashCommandQuery`: command only at
    start; plain `/usr/bin` with a slash slash not a macro; no macro
    mid-sentence). Local built-ins `/nr` (no response) and `/autocompact`
    (client-local housekeeping) remain client commands and are not sent to
    the computer as macro text, matching Scripta; `/skill-macros` opens the
    macro picker (`skill-macros-menu`) listing cached skills grouped `On
    your computer` / `Built in`, searchable, tap to insert `/slug ` into
    the composer.
  - Unknown slash text does not silently route; it stays ordinary text (a
    known macro chip is shown only when `slug` is in the cached list).
  - On send with a macro, the turn request carries
    `macro: {slug, args}`; the server resolves the `SKILL.md` body and
    appends it as a fenced instruction block (macros are **instructions**
    to the desk, fenced like other client-supplied blocks; user `args` is
    fenced as untrusted input), never as a second system prompt cache
    key unless the macro id is stable (put it in the volatile part so the
    stable page prefix cache stays).
  - Skill list is cached per account in `app:/data/skills-cache.json` for
    the picker/offline; sending a macro requires the computer to resolve
    it (offline: the local responder may use the cached body for a local
    answer only, never invent a desk request).
  - Target defaults to the macro's `target` if set, else current target;
    selecting a macro with a different target shows the target word in the
    chip and updates the composer target on send.

### 4.4 Dual voice modes (mapped from Scripta)

Two separate, explicit controls; no hidden hold/drag:

1. **Dictation into the composer (`Dictate`):** `chat-dictate` button (Mic
   icon, `aria-label="Dictate"` / `"Stop dictating"`). It uses the
   listener's native speech recognizer (Fluid Speech Mini/Parakeet EOU via
   the existing voice engine) through a small native adapter (listed
   voice files only; one narrow `voice*` op e.g. `voiceDictate` is covered
   by the existing `name voice*` line in the voice list — no ceiling
   growth). Shared Exact owns the controller (`composer.ts`):
   - states `idle | starting | dictating | stopping`; elapsed timer from
     `clock` facts (telemetry/heartbeat pattern, no wall clock in sources);
     partial `LiveTranscript {confirmed, volatile}` shown as
     `chat-dictation` line; caret position tracked from input selection
     (or end if unavailable).
   - starting/stopping is single-flight; a second press stops and returns
     the final transcript once, inserted at the caret with Scripta
     `spliceDictation` spacing rules (before punctuation no added space;
     preserve user text); dictation **never auto-sends**.
   - cancel (close chat, sign-out, live voice start) discards the pending
     capture; mic permission follows existing `micask.ts` plain line +
     system prompt; no microphone opened on page load.
   - errors map to plain lines (permission, no model, no speech heard) and
     keep the composer text; sign-out wipes dictation state.
2. **Live voice conversation (`Live voice`):** `bar-mic` / menu row toggles
   hands-free (`bi.handsFree`); the shared conversation state machine is
   the Agentic split from Scripta `useVoiceChat` + `voice-chat-contract`:
   - Native engine (existing `AutoradioKit` voice files): one audio
     session, VAD/EOU/Smart Turn/endpointing, barge-in detection (speech +
     non-echo words), speaker check, on-device speech in/out, clause
     player, interrupted-playback fraction.
   - Shared Exact `voice-pipeline.ts` (Slice 3 moves the remaining native
     orchestration here; Slice 2 wires mode state and reuses the current
     native turn): turns with `turnId`, streaming desk text cut into
     clauses (`ClauseCutter` port in shared TS), speakable normalization,
     `SpeakableStream`, clause queue to native speaker with exactly one
     clause prepared ahead, barge-in cancels the answer and keeps what was
     heard, `continues` replaces the just-sent prompt via a branch/new
     turn, spoken-steps queue, interaction with the <2B local stream
     (§5.1/5.2), and recording heard words in the turn record.
   - Both modes share one `VoiceInputMode` enum in `chat.ts`; starting live
     voice stops dictation and dismisses the keyboard; manual send while
     live voice is active is allowed and cancels current answer if needed
     (explicit Cancel button `bar-cancel` on the listen row); switching
     mode never loses the draft.
   - Native boundary: no new Swift/Kotlin file or non-voice name; only
     voice-list files change (adapter/op additions named `voice*`).

### 4.5 Learned reprompt policy (replacing `"Ask about this page…"`)

**Principle:** the placeholder in the prompt bar/chat surface is a learned,
per-user reprompt. It may legitimately be **empty** (listener prefers a
clean field for this context). The server never invents a fallback string;
the UI never hard-codes one. All policy is readable/editable text in the
listener's notebook on their computer, all learning signals are observable
user actions, and the four-stroke loop is explicit on the tape.

#### Data and schema

- **Notebook section** `## How I ask` in the listener's `My notebook`
  Texture document (same notebook, revision and strike semantics as
  `docs/design/autoradio-learned-document-2026-11-17.md`). One line per
  candidate, parsed by `internal/agentcore/reprompt_profile.go`:

  ```
  ## How I ask
  - [mode=manual target=desk:autoradio page=story] "Ask about this story" [R1 · accepted 6 of 9]
  - [mode=manual target=desk:autoradio page=any] "" [R2 · accepted 7 of 10]
  - [mode=manual target=room] "" [R3 · accepted 4 of 6]
  ```

  Grammar:
  - selector brackets: zero or more `key=value` tokens, keys in
    `mode` (`manual|voice`), `target` (`desk:<slug>|room|any`),
    `page` (page kind from `ui.contract kindOf`, e.g. `story|paper|radio|
    podcast|mail|file|texture|conversation|any`), `daypart`
    (`morning|afternoon|evening|night|any`); omitted key means `any`;
  - candidate is a JSON string literal (so `""` is explicit empty; max 80
    UTF-8 bytes after JSON decode, one line, no control chars, no `<<<`/
    fence tokens; optional literal slots `{{title}}`, `{{target}}` bounded
    to the current page title/target label, escaped as plain text);
  - trailing tag `[R<n> · accepted <a> of <m>]` is recomputed by the
    computer from the ledger on notebook write; the author may not set it
    as evidence (same rule as `[L<n> · heard]`).
  - max 40 lines; listener edits/ deletes go through the notebook's
    Texture owner revision. A struck/deleted line is never re-proposed
    from the same outcome cites (reuse existing strike validator).
- **Context key** (server and client compute identically, bounded):
  `mode` (`manual|voice`) + `target` (`desk:<slug>` or `room`) + `pageKind`
  + `daypart` (`morning` 05–11, `afternoon` 12–16, `evening` 17–21, `night`
  22–04, from server/page clock fact; offline uses the device clock fact
  when known else `any`). `daypart` is only used when the device/clock fact
  exists; offline without a clock falls back to `any`.
- **Wire shapes** (`internal/agentcore/api_autoradio_reprompt.go`):
  - `GET /api/autoradio/reprompt?mode=&target=&page_kind=&daypart=&title=`
    → `200 {"revision":"<sha256 of profile lines>","line_id":"R1|" ,
    "text":"...","context_key":"...","p_accept":0.667,"source":"profile"}`
    (`text` may be `""`; `line_id` empty when no line matches; `p_accept`
    is `(a+1)/(m+2)` from that line's ledger counts; no model call; read
    only; auth required).
  - `POST /api/autoradio/reprompt/exposure` body
    `{"exposure_id","line_id","revision","context_key","text","shown_at"}`
    → validates all fields (exposure_id same grammar as `turn_id`, text
    ≤80 bytes and must equal the profile line's text for that revision,
    context_key bounded 200 bytes); writes one precommitment record
    `autoradio.reprompt_forecast` id `rpf:<exposure_id>` **before**
    answering `200 {"claim_id":"rpf:<exposure_id>","p_accept":p}`.
    SubjectRefs: `line_id`, `context_key`, `policy_revision`, `text_sha256`,
    `p_accept`; forecast event `p_success = p_accept`; `caused_by =
    reprompt:<line_id>`; `settle_by = shown_at + 60s`. Idempotent: same
    exposure_id replays the same claim; different body → 409.
  - `POST /api/autoradio/reprompt/outcome` body
    `{"exposure_id","outcome":"sent_same"|"sent_edited"|"sent_other"|
    "started_voice"|"opened_menu"|"dismissed"|"lapsed","sent_sha256"?,
    "overlap"?}` → settles the open claim once, writes one Report outcome
    record `autoradio.reprompt_outcome` id `rpo:<exposure_id>` linked to
    the forecast, returns `{"status":"settled"|"duplicate",
    "accepted":bool,"brier":number}`. `409` if unknown exposure; duplicate
    outcome idempotent. Bounds: overlap [0,1] if present, outcome in enum;
    no calls outward. Settlement truth (user action, never model score):
    - non-empty candidate: `accepted = true` for `sent_same` or
      `sent_edited` with `overlap >= 0.5`; all others false.
    - empty candidate: `accepted = true` for any `sent_*` or
      `started_voice` (the listener engaged with the clean field); false
      for `opened_menu`/`dismissed`/`lapsed`.
    Brier = `(p_accept - 1)^2` if accepted else `(p_accept - 0)^2`,
    recorded through the existing calibration ledger (`internal/calibration`)
    like other Autoradio forecasts.
- **Profile resolution** (`reprompt_profile.go`): parse notebook section
  safely (bounded 8 KB, 40 lines, reject malformed line, keep others);
  filter lines where selector matches all non-`any` fields; rank by
  specificity (number of specified fields) then higher posterior
  `p_accept`; if no line matches, answer `text:""`, `line_id:""`,
  `p_accept:0` (mastery = empty default, never a hard-coded sentence). The
  listener can force empty for a context by adding the explicit `""` line
  for that selector with the highest specificity. Deterministic; no
  hidden profile table.
- **Four-stroke loop:**
  1. **Forecast (precommit):** when shared Exact is about to show a
     reprompt (bar collapsed on a page or chat surface ambient placeholder
     for a context), it calls `GET /api/autoradio/reprompt`, caches the
     answer, and calls `POST /api/autoradio/reprompt/exposure` **before**
     revealing the text in the field. If exposure fails/offline, the
     placeholder may still show from cache, but no claim exists until
     flush; outcomes without a claim are dropped (never fabricated).
     The forecast is the line's learned `p_accept`.
  2. **Outcome:** `reprompt.ts` observes the first relevant act within 60 s
     of exposure while the field/surface remains the same: send matching
     candidate (`sent_same`), edit overlap ≥0.5 (`sent_edited`), other send
     (`sent_other`), live voice started (`started_voice`), target/mode menu
     opened first (`opened_menu`), collapsed without act (`dismissed`), or
     window elapsed (`lapsed`; client-side `after(60000, ...)` task on the
     surface clock, cancelled by act; if the app backgrounds, the next
     foreground reads facts and sends `lapsed` with the server's own time
     bound, never a steady timer in background). Outcomes are queued in
     `app:/data/reprompt-queue.json` (≤50, account-generation stamped) and
     sent once (exposure first, then outcome).
  3. **Lesson:** the notebook writer's next revision pass (existing
     `api_autoradio_notebook.go` / notebook writer path) reads settled
     `autoradio.reprompt_forecast`/`_outcome` rows and updates each line's
     `accepted a of m` tag and proposes new candidate lines (e.g. from
     repeated `sent_same`/`sent_edited` prompts in that context; an empty
     candidate is proposed when `accepted` rate of text candidates is no
     better than the empty candidate's). The notebook revision is a normal
     Texture desk/owner-app revision; listener edits/strikes override; no
     separate model loop writes hidden state.
  4. **Trust:** `p_accept` decides whether a non-empty candidate outranks
     the empty candidate in resolution (the empty candidate participates in
     the same posterior comparison when both match; ties prefer the more
     specific selector, then deterministic `line_id` order). This is a
     learned ranking, not an off-by-default switch or a quota; no call is
     rate-limited. The notebook shows the stats so rule 2 holds (nothing
     hidden).
- **Offline fallback:** `reprompt.ts` memoizes the last successful
  resolution per context key in `app:/data/reprompt-cache.json` (keyed by
  account generation + `revision`; wiped on sign-out in `account.ts`).
  When offline or the route is unreachable, the pure resolver picks from
  the cached last profile lines (same precedence) or `""` when no cached
  line matches. Never `"Ask about this page…"`. If the listener enters a
  different context offline with no cached candidate, placeholder is empty
  (deliberately empty is valid, no surprise text).
- **UI contract changes:**
  - `bar-types.contract` / `bar.contract`: add `RepromptInfo { text, lineId,
    revision, source }` (shape in `bar-types.contract`) and `bar.contract`
    props `rp: RepromptInfo`; delete literal `aim` ternary containing
    `"Ask about this page…"`; `derive placeholder = rp.text`. Keep a
    stable accessible `aria-label` on the input separate from placeholder:
    `aria-label` = target label + " message" (e.g. "Autoradio desk
    message"; in a room "Message <room name>"), never dependent on learned
    text. The narrow-width `"Ask…"` / `"Web address…"` strings are removed
    too or replaced by `rp.text` (URL mode uses the same reprompt or
    empty; placeholder is never functional).
  - `members-bar.contract` / `members-chat.contract`: resource
    `repromptInfo(mode, target, pageKind, daypart, title, tick)` asks the
    shared resolver; exposure/outcome actions call the shared client
    `reprompt.ts`; queue flush on sign-in/wake; `barFocus`/surface open
    triggers exposure once per line/revision/context.
  - `large title/placeholder` no longer used in tests; update
    `bar-url.test.contract`, `bar.test.ts`, `bar.contract` comments, and
    add a contract/TS test that scans all `*.contract`/`*.ts` for
    `"Ask about this page"` and fails if present.
- **Tests (written before implementation failure list):**
  - Go `internal/agentcore/api_autoradio_reprompt_test.go`:
    RP1 forecast record written before exposure returns; RP2 idempotent
    replay / conflicting replay 409; RP3 outcome settles once and computes
    Brier; RP4 empty candidate accepts on send/voice and rejects dismiss;
    RP5 bounds (text 80 bytes, 40 lines, exposure id grammar, outcome enum,
    context key) and auth; RP6 resolver precedence and explicit empty;
    RP7 no model call on GET/exposure/outcome; RP8 notebook tag recompute
    from ledger and strike blocks re-proposal; RP9 offline client queue is
    covered in Bun test.
  - `mobile/AutoradioLab/reprompt.test.ts`: resolver matching/specificity/
    tie, template slots escaped, cache fallback, intentional empty, no
    hard-coded string literal anywhere, queue single-flight and sign-out
    wipe, outcome event classification (same/edit/other/voice/menu/lapsed)
    and 60s window via clock facts not wall clock.
  - `bar.test.contract`: placeholder equals `rp.text` including empty;
    aria-label stable when empty; typing/send unaffected.

### 4.6 Slice 2 boundary and tests

- Shared files: `chat.contract`, `chat-types.contract`,
  `members-chat.contract`, `chat.ts`, `composer.ts`, `skill-macros.ts`,
  `reprompt.ts`, `reprompt-types` shape in `bar-types.contract`; edits to
  `bar.contract`, `bar-types.contract`, `bar.ts`, `members-bar.contract`,
  `spine.contract`, `app.contract`, `launcher.contract` (mode rows),
  `ornament.contract` (no new ornament here), `account.contract`/`account.ts`
  wipe additions for chat drafts/skills cache/reprompt cache/queue.
- Go files: `internal/agentcore/api_autoradio_reprompt.go`,
  `internal/agentcore/reprompt_profile.go`,
  `internal/agentcore/api_skills.go`, `internal/skillmacro/*.go`, routes in
  `internal/apihandler/routes.go`, new record kinds in
  `internal/types/autoradio_records.go` (or the existing record-kind file),
  additive request fields in `internal/agentcore/api_autoradio.go`
  (`mode`, `macro`, `attachments`, `thread_id`, `parent_turn_id`; old body
  without them behaves identically).
- Native: only existing listed voice files for dictation op adaptation;
  `check-autoradio-native-boundary` passes with counts unchanged.
- Tests: Bun contract build on Exact 2 and 3; `bun test` includes
  `chat.test.ts`, `composer.test.ts`, `skill-macros.test.ts`,
  `reprompt.test.ts`, updated `bar.test.ts`, `bar-url.test.ts` /
  `bar-url.test.contract`, `exact-facts.test.ts`; Go `go test
  ./internal/agentcore ./internal/skillmacro ./internal/types`; native
  boundary gate; staging proof of a signed-in manual chat turn with one
  uploaded file and one macro, and a reprompt exposure→outcome pair read
  back from `GET /api/autoradio/learning`.

## 5. Looping the cloud desk behind the <2B model; desks and Matrix

### 5.1 Exact handoff boundary: on-device <2B ↔ Autoradio cloud desk

**Tiers and authority:**

| Tier | Runs where | May see | May do | Ends when |
| --- | --- | --- | --- | --- |
| Local reflex / first speech (<2B: Qwen3-0.6B or chosen, plus System 1 classifier) | Phone native inference (only model/audio native; context/retrieval/policy shared Exact) | Phone-held context assembled by shared `retrieval-run.ts`/new `voice-context.ts`: page in front, run sheet/queue/deck, open pages, cached front, held stories/books/mail/notebook within size bounds, recent history | Speak at once from held context; classify `{transport_command, quick_local_answer, desk_ask, desk_handoff, other_desk, human_room}`; execute transport via existing shared `radioDo`/queue ops only; never invent URLs/citations; never claim a queue/state change; never write persistent state | Local stream cut at sentence boundary when cloud desk speech arrives; cancelled for `transport_command`; ended by listener barge-in |
| Autoradio cloud desk fast turn | Listener's Choir computer `POST /api/autoradio/turns` (same code reached from `/api/chat/turns` `desk:autoradio`) | Full request context: page text/title/address, heard, history (8), queue + candidates, programme, optional `attachments` (bounded text/refs resolved by computer), macro-resolved instructions (fenced), paper search block (public ask) | One streamed model call; streamed spoken answer; validated `queue_ops`; one optional `handoff` event; record tape request/Report with thread refs | Stream done/error; listener cancel; handoff dispatched |
| Texture / desk work (targeted edits, commentary, other desks) | Choir computer desks via existing `/api/texture/fork`/`/api/prompt-bar`/revision stream and new desk request records | Job record refs and objective; the desk's own context | Edit/create Texture revisions, write reports/artifacts, return desk response into thread; no queue mutation except explicit listener action | Desk completes with revision/Report or error/timeout/cancel |

**Handoff rules:**

- Local model **never** answers a request that requires authoritative state
  change or current world data from its own weights; its job is fast useful
  speech and routing. Shared `voice-pipeline.ts` always starts the cloud
  desk request in parallel with local speech for a `desk_ask`/`handoff`
  unless System 1 classifies pure transport/empty request. There is no
  timer deciding the handoff: desk first-sentence arrival (or error) is the
  signal, exactly the existing `cutLocal` behavior in `TurnEngine.swift:573`
  / `deskSpeaks`.
- Cloud desk **full context:** extend `autoradioRequest` additively with
  `mode: "voice"|"manual"`, `macro: {slug,args}`, `attachments:
  [{kind,address?,doc_id?,path?,title}]` (each validated; file text read
  max 48 KB per item, max 8 items; paths relative under computer files),
  `thread_id`, `parent_turn_id`. Existing fields unchanged; page text still
  48 KB, body still 256 KB. `/api/autoradio/turns` keeps its contract;
  `/api/chat/turns` (Slice 3) calls the same internal function so both
  paths produce identical speech/queue_ops/handoff/records for identical
  bodies.
- **Targeted Texture edits and commentary development:** the cloud desk
  may emit at most one `handoff` event (before `done`) when the request
  asks to change a document or develop commentary beyond a fast spoken
  answer:

  ```
  event: handoff
  data: {
    "turn_id":"...", "handoff_id":"hf-...",
    "kind":"texture.edit" | "commentary",
    "target_desk":"texture" | "research" | "management",
    "doc_id":"..." | null, "route":"..." | null,
    "objective":"...",
    "refs":[{"kind":"texture","doc_id":"...","revision":"..."} |
            {"kind":"pub","route":"..."}],
    "claim_id":"rphf:<turn_id>", "p_accept":0.62
  }
  ```

  - Server validates `kind`, `objective` (1..2000 bytes), refs (bounded,
    existing doc/route shapes only; no arbitrary URL), writes a
    precommitment directive/request record `rphf:<turn_id>` with
    `p_accept` and `settle_by` (the same desk workflow's acceptance) before
    emitting the event; token must not be spoken (same fence/cut rules as
    queue ops: the model writes handoff JSON inside a fenced block with the
    request token, the server cuts it like queue ops, never speaks it; one
    handoff max; malformed handoff is dropped and the turn proceeds as
    speech only). Use a new prompt section appended to the existing
    `internal/appdesk/firstparty_prompts/autoradio.md` for handoff JSON
    syntax (fenced section, like queue ops).
  - Shared client `chat-turn.ts` receives `handoff`: for `texture.edit`,
    calls existing `POST /api/texture/fork` (when a published story with no
    doc, using page publication version/manifest refs) or `POST
    /api/prompt-bar` with `focus: {app_agent_id:"texture", object_ref:
    doc_id}` and `command_id = turn_id + ":handoff"`; follows
    `/api/texture/documents/{id}/stream` and
    `/api/texture/revisions/{id}` (the logic currently in
    `ChoirDesk.swift`, moved to shared Exact) and renders revisions as
    thread artifacts/status. For `commentary`, it posts the objective+refs
    to the target desk through the desk target route (`/api/chat/turns` with
    `target:{kind:"desk",slug:target_desk}` and `parent_turn_id`), showing
    `status` rows and the desk's answer/artifact in the thread; the listener
    can queue/publish via existing explicit controls, no automatic
    programme mutation.
  - Forecast settlement: the `rphf` claim is settled by observable outcome
    of the Texture/desk work in the thread/notebook (accepted: the
    revision/artifact is kept or the desk report is delivered and not
    struck/discarded; rejected: discarded/struck/failed). No model
    self-score.
- **No switches / no rate limits:** all paths always on when signed in;
  platform capability (no key, no model) is a real refusal with the
  existing gate/line, not an off switch; no arbitrary model-call cap or
  timer around calls (existing real provider refusals/stream end/cancel
  only). Request bounds stay bounds on strangers.

### 5.2 Shared thin-client voice pipeline parity

Move the conversation orchestration currently in native Swift voice files
into shared Exact while native keeps only timing-critical audio and models:

- **Native (kept):** `LiveAudio.swift` engine/session, audio capture and
  playback; `Voice/*` endpointing/turn policy, barge-in/echo/speaker check,
  VAD/EOU/Smart Turn; `AutoradioModels/*` on-device models (llama.cpp,
  FluidAudio, Core ML, Phonon); `LocalSpeaker` played-sample clock;
  `TakeSession`; `Simplex` GPU. Native publishes raw facts through existing
  `barFacts`/`conversationEntries` extended with raw voice events
  (`voiceEvents` fields) and accepts clause commands through one `voice*`
  op (`voiceClause` / existing `voiceStop`), all covered by the existing
  `name voice*` list entry. No new native file or non-voice name.
- **Shared Exact (`voice-pipeline.ts`, `chat.ts`, `voice-queue.ts`,
  `radio-bridge.ts`):**
  - Turn state machine (from Scripta `useVoiceChat` + current
    `TurnEngine.swift`): `off | checking | setup | listening | thinking |
    speaking | error`; current `bi.state` mapping stays in `bar.ts`.
  - Streaming clause pipeline: `SpeakableStream` (port
    `spokenAnswer.ts`/`spokenPrefix.ts`), `ClauseCutter` (port
    `clauses.ts` tuned for Phonon/TinyVoca), one clause prepared ahead,
    played-clause callbacks drive heard words and interruption fraction;
    `bargeIn` cancels answer via `choirTalkCancel`/cancel request and keeps
    heard words; `continues` replaces the just-sent prompt via branch
    (new row under same parent) or new turn when not yet stored.
  - Local-first composition: shared starts local answer line stream from
    native local model facts (`LocalAck`/`LocalSpeaker`) and cloud desk
    stream concurrently; cuts local at sentence boundary when first cloud
    sentence arrives (`cutLocal`); on System 1 "nothing asked" cancels
    cloud request and copies local line to history; records both local and
    desk heards for next history.
  - Queue ops and heard record: applies `queue_ops` through
    `applyTurnOps` (`voice-queue.ts` already shared), records heard words
    on `spoken` endpoint/record (existing `api_autoradio_feedback` or chat
    turn record; Slice 3 extends shared turn record).
  - Voice mode parity with Scripta: `voice: true`/`mode:"voice"` adds the
    voice prompt section server-side per turn (a per-turn context section,
    not a changed stable system prompt) to prefer short spoken sentences,
    no markdown; full answer remains available for display.
- **Migration order:** Slice 3 introduces `voice-pipeline.ts` and moves
  `ChoirDesk.swift` polling/`AutoradioDesk.swift` request switching into
  shared `chat-turn.ts`; `TurnEngine.swift` becomes a thin adapter raising
  facts and obeying clause/turn commands (same listed file, lines fall).
  Delete the Swift file entries/lines from
  `scripts/autoradio-native-voice-list.txt` only if files are deleted;
  `scripts/autoradio-native-boundary` must pass (ceiling unchanged, voice
  list stale entries removed). Tests: Bun `voice-pipeline.test.ts` ports
  Scripta's turn/clause/barge-in cases and existing Swift trace fixtures
  (`mobile/fixtures/...`) into shared tests; Swift tests keep audio/model
  tests only.

### 5.3 One chat surface: addressing desks, other agents, and Matrix rooms

#### Target model and rules

Shared `chat-targets.ts`:

```
type ChatTarget =
  | { kind: "desk"; slug: string; label: string; accepts: string[] }
  | { kind: "room"; home: string; roomId: string; name: string;
      encryption: "hybrid" | "unsupported" | "none" }
```

- `GET /api/chat/targets` (computer route, auth required) returns
  `{"default":"autoradio","desks":[{"slug":"autoradio","label":"Autoradio",
  "accepts":["voice","manual","edit","commentary"]},{"slug":"management",
  ...},{"slug":"research",...},{"slug":"texture",...}]}` derived from
  registered desks in `internal/deskmanifest`/`internal/appdesk`
  (`desks/state` source), never a hard-coded client list. Rooms come from
  the local Matrix `RoomClientPort` state, not the computer.
- **Desk addressing:** typing `@<slug>` at the start of a word in the chat
  composer (only when a picker/registered desk list is loaded) switches the
  turn's target to `desk:<slug>` and shows a target word in the header; an
  unknown `@word` stays plain text (no silent target change). Selecting via
  the target menu (`chat-target`) sets the active target persistently for
  that surface. Each desk target has its own thread (switch target opens
  that target's thread; `turn_id` includes target, threads never mix
  targets). `@autoradio` is the default; `@texture`, `@research`,
  `@management` map to their desks.
- **Human rooms:** choosing a room from the target menu (or Rooms mode)
  opens a Matrix room conversation in the same surface; users address
  people by selecting a room or contact, not by `@tag` inside a room.
  **In Rooms mode the composer treats `@` as inert plain text** (ported
  from Scripta `MessageComposer.tsx`: no mention picker, no autocomplete,
  no bot summon). This preserves the owner ruling: human rooms stay
  human-only, no agent is a room member, no agent sends to a room; AI-made
  content can appear only as an embed/link in a person's own message. Any
  existing Scripta agent-principal routes (`matrix-identity/agents.ts`
  `a…` localparts) are **not** ported to Choir rooms; room participants are
  `p…` person accounts only.
- **Target menu UI** in `chat.contract`: a list grouped `Desks` (from
  `/api/chat/targets`) and `People & rooms` (from `RoomClientPort`), each
  row label + status/encryption word; selecting updates `chatTarget` and
  thread; Rooms entries show `Hybrid encrypted` (never "post-quantum"
  until audit), `Plain` refused for sending, `Unsupported` with the room's
  algorithm reason; no switch/gating.

#### Server routes and records (Choir computer)

Add `internal/agentcore/api_chat.go`, `api_chat_threads.go`,
`api_chat_targets.go` and register in `internal/apihandler/routes.go`:

- `POST /api/chat/turns` (auth via proxy/trusted user header, same auth as
  `/api/autoradio/turns`; body ≤256 KB; unknown fields refused except
  context objects as in autoradio):
  - `turn_id` required `[A-Za-z0-9][A-Za-z0-9_.-]{0,63}`;
  - `thread_id` required for desk threads (`[A-Za-z0-9][A-Za-z0-9_.-]{0,63}`);
  - `parent_turn_id` optional; names the prompt turn this prompt follows
    or branches from (branch = same parent as the turn it replaces);
  - `target`: `{"kind":"desk","slug":"autoradio"|...}`; `{"kind":"room",...}`
    is refused `400 "rooms are sent to the Matrix homeserver, not the computer"`
    (server never proxies room plaintext);
  - `mode`: `"manual"|"voice"` (default manual);
  - either `words` (1..2000 bytes) or `macro: {slug, args?}` (args ≤2000);
    both allowed (macro body fenced, args fenced as user input);
  - `attachments`: ≤8 `{kind:"file"|"texture"|"story"|"mail", path?/
    doc_id?/address?, title}`; validated;
  - `page`, `heard`, `programme`, `history`, `queue`, `candidates` as
    existing autoradio request (same bounds); `macro`/`attachments` are
    included in the tape request refs by hash, never raw file bytes.
  - Response SSE `Content-Type: text/event-stream`:
    - `desk:autoradio`: identical events to `/api/autoradio/turns`
      (`speech`, `queue_ops`, `handoff`, `error`, `done`) by invoking the
      shared internal `runAutoradioTurn` with additive fields; no second
      implementation; `done` includes `thread_id`, `reply_turn_id`;
    - `desk:texture`: validates and calls the extracted
      `textureowner.SubmitPromptBar` (same code path as `/api/prompt-bar`
      /fork; refactor `internal/textureowner/prompt_bar.go` to expose a
      service function, handler stays thin) and streams `status` /
      `artifact` / `speech` (if texture changes?) / `done` events;
    - `desk:research` / `desk:management` / other registered desks: writes
      one precommitment request record `chat-desk-req:<turn_id>` (with
      `p_success` forecast and `accepts` target, objective=words/macro
      resolved, refs) and wakes/enqueues the desk's request path (existing
      desk/inbox machinery in `internal/agentcore`), writes an immediate
      `status` event ("Handed to <desk>"), streams additional `status`
      events if the desk delivers within the same request or ends with
      `{"status":"queued"}`/`done`; result arrives later as a desk Report
      /artifact row in the thread (poll/stream thread route below).
  - Every turn writes/links tape records with SubjectRefs `thread_id`,
    `parent_turn_id`, `target`, `mode`, `status`, `words_sha256`,
    `macro_slug`, `attachment_count`; a request record is written before
    wake/model call. The `autoradio` turn record IDs stay
    `autoradio-turn-*` for backward compatibility with existing learning
    readers; generic desk turns use `chat-turn-req:<turn_id>` /
    `chat-turn-rep:<turn_id>` (add `chat.prompt`/`chat.reply` record kinds
    in `internal/types` with same owner-private labels; writer registration
    in `internal/objectgraph`/reducer tests updated per existing gates).
- `GET /api/chat/targets` (above).
- `GET /api/chat/threads?limit=&after=` returns bounded thread summaries
  (`thread_id`, `target`, `title` from first prompt excerpt ≤120 chars,
  `updated_at`, `turn_count`) derived from the user's own turn records;
  `GET /api/chat/threads/<thread_id>` returns all rows in the thread
  (`ChatRow`: `turn_id`, `thread_id`, `parent_turn_id`, `role`,
  `target`, `text`, `status`, `attachments` metadata only, `macro_slug`,
  `artifacts`, `created_at`) oldest first; unknown thread 404; owner-only;
  bounded row count/pagination; no raw file bytes/keys.
- `POST /api/chat/threads/<thread_id>/branches` (optional convenience):
  body `{from_turn_id, words, attachments?, macro?}` → creates a sibling
  prompt turn under `from_turn_id`'s parent and returns the new row/stream
  (same code as posting `/api/chat/turns` with `parent_turn_id`); or the
  client sends `/api/chat/turns` directly with `parent_turn_id` — one
  implementation in `api_chat.go`. Editing a prompt creates a new prompt
  row with same parent (old rows immutable); regenerate creates a new reply
  row under the same prompt; sibling navigation is pure client
  `chat-tree.ts` over the rows; leaf cursor is client-local
  (`app:/data/chat-leaves.json`, wiped on sign-out), never a second server
  state copy.

### 5.4 Matrix human rooms and Scripta thin client

#### Go platform identity bridge (`internal/matrixidentity`)

Move/extend Scripta's tested identity contract into go-choir's platform
process (the `proxy` binary / platform handlers; no per-computer state):

- Config in `internal/matrixidentity/config.go`: enabled when the
  deployment sets all of:
  `CHOIR_MATRIX_ENABLED=true`, `CHOIR_MATRIX_SERVER_NAME=matrix-a.choir-ip.com`
  (or `matrix-b.choir-ip.com`), `CHOIR_MATRIX_HOMESERVER_URL` (private
  URL, e.g. `http://127.0.0.1:18008`), `CHOIR_MATRIX_HOMESERVER_PUBLIC_URL`
  (`https://matrix-a.choir-ip.com`), `CHOIR_MATRIX_REGISTRATION_SHARED_SECRET`
  (read from secrets file, matches `/run/choir-secrets/
  registration-shared-secret`), `CHOIR_MATRIX_LOGIN_JWT_PRIVATE_KEY` (EdDSA
  PEM/seed whose public half is `/run/choir-secrets/login-jwt-pub` on the
  homeserver), `CHOIR_MATRIX_LOGIN_JWT_ISSUER` (`chat-identity/node-a` or
  `chat-identity/node-b`). No secrets in `/nix/store`; config fail-fast when
  enabled and incomplete (same spirit as Scripta `matrixIdentityConfig.ts`),
  and inert/404 when disabled (owner may enable per deployment; capability
  refusal, not a hidden feature switch).
- Store in platform control DB (`internal/platform` schema migration):
  `matrix_accounts(user_id, server_name, localpart, matrix_user_id,
  state active|closed, created_at)` — no access tokens, no passwords, no
  keys; `matrix_handles(user_id, server_name, handle, display_name,
  updated_at)` unique local handle; `matrix_identity_resets` only if reset
  flow is ported (optional for Slice 4; safe minimum can omit destructive
  reset or keep Scripta's re-auth guarded route). Registration uses the
  Synapse/Tuwunel shared-secret MAC (`registrationMac` in
  `internal/matrixidentity/homeserver.go`, ported from Scripta
  `matrixIdentity.homeserver.ts`), then a login token minted with EdDSA JWT
  (`{"type":"org.matrix.login.jwt","token":...}` exchange in client) — the
  homeservers' `jwtIssuer` values must match; Tuwunel/Synapse admin calls
  use `adminAccessToken` from secrets and never the "login as user" route
  (tokens ephemeral, never kept).
- Routes in `internal/proxy/matrix_identity.go`, registered in
  `internal/proxy/guest_reach.go` (public `/api/platform/matrix/*` before
  generic `/api/`), all authenticated by Choir session/passkey, no-store,
  per-account limits on destructive routes, no token in logs/URLs:
  - `GET  /api/platform/matrix/account` —
    `{enabled, server_name, homeserver_base_url, user_id, state}` or
    `{enabled:false}`; no creation/token.
  - `POST /api/platform/matrix/session` — ensure account, return
    `{homeserver_base_url, server_name, user_id, login_token, expires_in}`.
  - `GET  /api/platform/matrix/devices`; `DELETE
    /api/platform/matrix/devices/{deviceId}`; `POST
    /api/platform/matrix/devices/remove-all` (recent-sign-in/MFA gated).
  - `GET/PUT /api/platform/matrix/handle` (server-local unique handle) and
    `POST /api/platform/matrix/contacts/search` (local directory search by
    handle/display name — no public directory).
  - Account deletion hook: extend `internal/platform/account_purge.go` to
    deactivate the Matrix account (`deactivateUser`) and delete the rows
    on Choir account deletion.
  - Do **not** port Scripta's agent principal provisioning (`a…` accounts)
    or agent-member rooms; human-only rooms.
- Homeserver/federation proof: extend `scripts/proofs/matrix-federation.sh`
  (or new `scripts/proofs/choir-matrix-identity.sh`) to set the login JWT
  key pair once via deployment secrets, create two persons on `matrix-a`
  and two on `matrix-b` through the routes, log in via the JWT exchange,
  create a hybrid-encrypted room, invite/join across homeservers, send a
  message, and assert stock clients cannot read hybrid rooms. Nix changes:
  document/provision the platform secret names in `nix/choir-site.nix` /
  host secret files only (no `/nix/store` secrets), verify `.well-known`
  and `/_matrix/*` proxies.

#### Hybrid Matrix client in the chat surface

- Shared Exact `chat-rooms.ts` defines a `RoomClientPort` (intentionally
  matching the semantic boundary of Scripta's `CryptoPort` + client):
  `listRooms`, `openRoom(roomId)`, `sendText(roomId, text)`, `syncState`,
  `verification/safety state`, `close`; messages are plain data rows only;
  no keys or plaintext stored by Choir.
- **Host A (ships in Slice 4): Scripta web/desktop thin client.** Keep
  Scripta's `frontend/src/app/lib/chat/*` Matrix thin client (`client.ts`
  sync loop + `store.ts` + `crypto.worker.ts` + `matrix/transport`),
  `packages/chat-crypto` release, and `components/directchat/*` UI for
  rooms; point identity calls to `/api/platform/matrix/*`; keep
  `MessageComposer` `@` inert and text-only sending; keep safety modals
  (identity change, verification, report/block as already built or
  existing scope). The worker/WASM loading and release verification stay as
  in Scripta `copy-chat-crypto.mjs`/CI; this is the proven host for
  `matrix-a`/`matrix-b` rooms.
- **Phone Exact app (Autoradio):** shared `chat.contract` renders the same
  Rooms target and room surface against `RoomClientPort` **where a host
  implements it**. Exact/Hermes on iOS/Android has no shipping WebAssembly
  crypto host today (Exact's Rust module support is development-only) and
  adding a native crypto stack would violate the native boundary; therefore
  the iOS/Android Exact app does **not** ship human rooms in Slice 4. The
  Rooms menu row shows the truthful line "Human rooms are on the Scripta
  web/desktop client today" (no fake disabled toggle; the surface exists
  when a `RoomClientPort` host is supplied, e.g. Exact web target/Scripta).
  A follow-up slice is required to bundle the hybrid crypto port in the
  signed app (named residual; never load server code at launch per the chat
  report). Desk targets `(a)` and `(b)` work fully on the phone in Slices
  2–3.
- Scripta's existing `packages/pqolm`/`matrix-crypto`/`chat-crypto`
  remain the cryptographic implementation; no new crypto code is written
  here, and the unaudited/no-"post-quantum"-claim rule stands. No classical
  fallback, no key backup, hybrid room algorithm only.

#### Turning Scripta into a client of Choir (no duplicated backend state)

Scripta changes are in `/Users/wiz/Dev/scripta` under its own lane; this
document names the contract and migration:

| Scripta area today | Change in Scripta | Choir authority |
| --- | --- | --- |
| `backend/src/modules/chat/{engine,chat.turn,chat.service,chat.branches,...}`, `chat_*` tables, connectors in shared turns | Remove chat turn/loop backend and DB ownership; frontend calls Choir `/api/chat/turns` / `/api/chat/threads` through `backend/src/modules/choir/choir.gateway.ts` (or direct signed key/Choir session). Port `useChatBranchActions.ts`/`BranchNavigator.tsx` to read rows from Choir thread and send `parent_turn_id`; branch tree is client-rendered; prompt branch rows are stored once on the computer. | Choir computer `internal/agentcore/api_chat.go`, tape turn records |
| `backend/src/modules/matrix-identity/*`, tables `matrix_accounts` etc. | Remove/replace with calls to Choir platform `/api/platform/matrix/*`; keep only existing linked-account handoff during migration. Delete `matrixIdentity.agents.ts` agent-invite path from product rooms. | Choir platform `internal/matrixidentity`, `internal/proxy/matrix_identity.go` |
| `backend/src/modules/audio/*` server transcription/speech, `frontend/src/app/lib/voice/*` server paths | Keep on-device/shared thin-client voice; server audio routes become optional proxy only if Choir computer voice is unavailable; no second voice state backend. | Choir computer voice/turn pipeline; shared voice contract |
| `backend/src/modules/workflows/*`, `skills`, `workflows.skills.ts`/`skillImport.ts` DB | Move skill macro storage/import to Choir computer `/skills/macros` + `/api/skills`; Scripta composer consumes `/api/skills`; keep `/nr` and `/autocompact` as client-local commands; delete duplicated workflow skill DB rows. | Choir computer `internal/skillmacro`, `/api/skills` |
| `backend/src/modules/choir/{choir.gateway,choir.connections,choir.handoff}.ts`, `choir_identity_links` | Thin gateway only: sealed Choir per-user credential + identity link; used for `/api/chat/*`, `/api/skills`, `/api/files`, `/api/autoradio/*`. No business data stored in Scripta Postgres; thread/desk/notebook data remains on Choir computer. | Choir platform auth/computer API |
| `frontend/src/app/components/directchat/*`, `frontend/src/app/lib/chat/*` | Keep as Scripta web/desktop UI for human rooms; align labels/behaviour to Choir chat surface (no bot tags, target menu, safety); no duplicated room history on Scripta backend. | Matrix homeservers + local crypto store |
| `frontend/src/app/components/assistant/{ChatInput,useDictation,useVoiceChat,...}` | Retain/reuse patterns in Scripta web while wiring turns to Choir `/api/chat/turns`; remove attachments/chat state duplicates; drafts stay client memory; UI remains compatible with the same protocol. | Choir computer chat/turn routes |

Acceptance for Slice 4: a person signs into Choir on the Scripta web
client, opens Manual chat, addresses `@autoradio`/`@research` and sees the
same desk thread via Choir computer API; opens a Matrix room, verifies a
device, sends a hybrid-encrypted message to a person whose home is the
other service VM (`matrix-b`), and the homeserver stores only ciphertext;
Scripta Postgres contains no chat message/thread/skill content rows from
the new path; the routing/identity tests and `matrix-federation.sh` pass.

## 6. Ordered vertical slices

Each slice is independently shippable to `main` after normal repo checks,
has explicit rollback (revert) and does not raise the native ceiling.
Staging deploy + deployed proof follow the landing contract; no switches.

### Slice 1 — Multi-dimensional surfaces, Gzhel axis, Simplex decoupling
- **Class:** orange (UI behavior/contracts). Rollback: revert.
- **Files:** add `mobile/AutoradioLab/axis.contract`, `axis.test.contract`;
  edit `ornament.contract`, `radio.contract`, `paper.contract`,
  `podcasts.contract`, `members-radio.contract`, `members-paper.contract`,
  `members-shows.contract`, `members-podcasts.contract`,
  `members-stack.contract`, `pages.contract`, `launcher.contract`,
  `bar.contract`, `spine.contract`, `app.contract`, `reader.contract`,
  `members-reader.contract`, `radio-page.ts`, `radio-types.contract`;
  tests `radio.test.ts`, `radio-page.test.ts`, `paper.test.ts`,
  `podcasts.test.ts`, `rothko-typography.test.ts`,
  `contract-design-rules.test.ts`, `glass-spacing.test.ts`,
  `build2-perf.test.ts`, `pages-perf.test.contract`, `bar.test.contract`
  (+ optional `bar.test.ts`), `SimplexTests.swift`; update
  `mobile/scripts/proof-real.sh` (lead build); regenerate `exact.json` and
  `interface/*.json` with `sync-exact-package.sh`.
- **Behavior:** §3 and §4.1. No Go/network/native production logic change.
- **Proof:** Exact contract build on Exact 2 and Exact 3; `bun test` in
  `mobile/AutoradioLab`; simulator tour for axis seams / drag / tap /
  reduced motion / Simplex unchanged; native boundary gate count equal
  ceiling; eventually staging phone proof.
- **Zero-regression guards:** no new `.swift`/`.kt`; `check-autoradio-native-boundary`
  green; no `pan` on page host; every kept surface test id still present
  except the explicit removed list; old `Ask about this page` still owned
  by Slice 2 (bar not yet changed here beyond Simplex props).

### Slice 2 — Full-screen chat surface, composer tools, dual voice, learned reprompt
- **Class:** red for the reprompt tape records + risk to voice path (two
  review seats: seat 1 DeepSeek v4.1 Flash via OpenCode, seat 2 Claude
  Sonnet 5.5 via Claude); UI-only sub-slice 2a (chat surface/upload/skills
  picker) may be orange and land first, reprompt 2b red. Rollback: revert.
- **Files:** add `chat.contract`, `chat-types.contract`,
  `members-chat.contract`, `chat.ts`, `composer.ts`, `skill-macros.ts`,
  `reprompt.ts`; edit `bar.contract`, `bar-types.contract`, `bar.ts`,
  `members-bar.contract`, `spine.contract`, `app.contract`,
  `launcher.contract`, `account.contract`, `consent.contract` if needed for
  gate reuse, `files.ts` only for picker helper if extracted; tests
  `chat.test.ts`, `composer.test.ts`, `skill-macros.test.ts`,
  `reprompt.test.ts`, `bar.test.ts`, `bar-url.test.ts`,
  `bar-url.test.contract`, `exact-facts.test.ts`, contract design/typography
  tests; Go new `internal/agentcore/api_autoradio_reprompt.go`,
  `internal/agentcore/reprompt_profile.go`, `internal/agentcore/api_skills.go`,
  `internal/skillmacro/{skillmacro.go,skillmacro_test.go}`,
  `internal/agentcore/api_autoradio_reprompt_test.go`,
  `internal/agentcore/api_skills_test.go`, `internal/types/autoradio_records.go`
  (new kinds), additive fields in `internal/agentcore/api_autoradio.go`
  (+ tests), `internal/apihandler/routes.go` (register `/api/skills`,
  `/api/autoradio/reprompt*`, `/api/skills/import`).
- **Native:** only existing voice-list files if a `voiceDictate` op is
  added; no new file/name outside `voice*`; boundary gate unchanged.
- **Behavior:** §4.2–4.5: full-screen manual/voice chat surface, file
  upload via computer Files, `/skill-macros` listing/inserting/resolution,
  dictation into composer, live voice mode toggle, learned reprompt
  server/notebook/tape loop + offline empty/cache fallback.
- **Proof:** Bun + Go suites; staging signed-in manual chat with uploaded
  file + macro; reprompt exposure/outcome visible in
  `GET /api/autoradio/learning` and notebook line stats update after
  notebook writer pass; offline (airplane mode) shows cached/empty
  placeholder, never the deleted literal.
- **Guards:** no literal `"Ask about this page…"` anywhere (test);
  `check-autoradio-native-boundary`; no model call on reprompt reads;
  no new tape writer bypasses the ledger; `scripts/check-entries`,
  `check-doc-standing`, `check-goal-files`.

### Slice 3 — Cloud desk loop, shared thin-client voice pipeline, multi-agent addressing
- **Class:** red (desk/precommitment records, tape, voice orchestration and
  new `/api/chat/turns` target router; two seats). Rollback: revert.
- **Files:** add `mobile/AutoradioLab/chat-targets.ts`, `chat-tree.ts`,
  `chat-turn.ts`, `voice-pipeline.ts`, `chat-targets.types.contract`
  (or extend `chat-types.contract`); edit `chat.contract`, `chat.ts`,
  `members-chat.contract`, `radio-bridge.ts`, `voice-queue.ts`,
  `retrieval-run.ts`, `voice-facts.ts`, `radio-writer.ts`/`radio-runtime.ts`
  where handoff/queue/thread flows meet; tests `chat-targets.test.ts`,
  `chat-tree.test.ts`, `chat-turn.test.ts`, `voice-pipeline.test.ts`
  (ported Scripta turn/clause/barge-in cases + Swift traces). Native:
  edit listed voice files only (`TurnEngine.swift`,
  `Choir/AutoradioDesk.swift`, `Choir/ChoirDesk.swift`,
  `Choir/ChoirSystem1.swift`, `Choir/ChoirPlayback?` no; `Voice/*` adapter
  if needed), `scripts/autoradio-native-voice-list.txt` if files deleted;
  no ceiling raise. Go add `internal/agentcore/api_chat.go`,
  `api_chat_threads.go`, `api_chat_targets.go`, `api_autoradio_handoff.go`
  (or inside api_autoradio.go), `internal/types` chat record kinds,
  refactor `internal/agentcore/api_autoradio.go` internal turn entry and
  `internal/textureowner/prompt_bar.go` exported submit, extend
  `internal/appdesk/firstparty_prompts/autoradio.md` with handoff fence
  section, routes in `internal/apihandler/routes.go`; tests
  `api_chat_test.go`, `api_chat_threads_test.go`,
  `api_chat_targets_test.go`, `api_autoradio_handoff_test.go`,
  `api_autoradio_test.go` compatibility (same response for old route),
  `api_autoradio_queue_test.go` unchanged, native boundary, `rothko`/
  contract tests.
- **Behavior:** §5.1–5.3: shared voice pipeline/unified turn state; local
  <2B first speech + cloud Autoradio desk full context; `handoff` to
  Texture edit / commentary desk with claim; `/api/chat/turns`,
  `/api/chat/threads`, `/api/chat/targets`; `@management`/`@research`/
  `@texture` desk targeting with precommitment request records and
  thread tree/branches; Rooms port seam exists only where host supplies it.
- **Proof:** Go suites; Bun suites; staging proof script
  `scripts/proofs/autoradio-chat-desk.sh` (ask Autoradio via manual chat,
  verify queue ops unchanged behavior, request a targeted story edit and
  see a new Texture revision in the thread, ask `@research` and see request
  record + reply/status); existing
  `scripts/proofs/autoradio-ask-paper.sh` still passes; native boundary
  gate green (ceiling unchanged or lower).
- **Guards:** `/api/autoradio/turns` response compatibility test (old body
  byte-identical records/events for fixed fake stream); one
  `runAutoradioTurn` implementation; no agent room membership; no model
  call rate limits.

### Slice 4 — Matrix human rooms and Scripta as a thin Choir client
- **Class:** red (identity/auth, Matrix homeservers, room state, crypto,
  account deletion, cross-repo migration; two seats + owner/security
  receipts for guest-security/identity paths as required). Rollback:
  revert and deactivate created test accounts; no production data
  migration without owner act.
- **Files (go-choir):** add `internal/matrixidentity/{config.go,
  homeserver.go,store.go,session.go,devices.go,handles.go,contacts.go,
  deactivate.go,config_test.go,homeserver_test.go,session_test.go,
  devices_test.go,handles_test.go,deactivate_test.go}`,
  `internal/proxy/matrix_identity.go` + tests, schema migration for
  platform tables (`internal/platform/` migration list/registration),
  route registration in `internal/proxy/guest_reach.go` (public
  `/api/platform/matrix/*`), account purge extension in
  `internal/platform/account_purge.go` + tests, config docs/secrets wiring
  in nix site/host secret files (no store), extend
  `scripts/proofs/matrix-federation.sh` or new
  `scripts/proofs/choir-matrix-identity.sh`; add shared `chat-rooms.ts`
  port + room target UI tests in `mobile/AutoradioLab` (Rooms mode
  surface, `RoomClientPort` seam, no false send). Host A in Scripta
  (own repo lane; named files): update `backend/src/modules/choir/*`,
  delete/replace `backend/src/modules/chat/*` backend state,
  `backend/src/modules/matrix-identity/*`, duplicate workflow skills
  storage, point `frontend/src/app/lib/chat/*` and
  `components/directchat/*` at `/api/platform/matrix/*` and Choir
  `/api/chat/*`; keep `packages/pqolm`/`matrix-crypto`/`chat-crypto`.
- **Behavior:** §5.4: Matrix identity bridge routes, JWT login against
  `matrix-a`/`matrix-b`, hybrid-encrypted human rooms on Scripta
  web/desktop chat surface, room target in shared chat surface contract,
  Scripta thin client with no duplicated backend state.
- **Proof:** Go/unit + staging identity routes + `matrix-federation.sh`
  live proof (JWT login, hybrid room, cross-node federation, plaintext not
  in homeserver stores, stock client cannot decrypt); Scripta frontend tests
  + build with no duplicated chat DB path; owner reviews no "post-quantum"
  wording before audit; deployed proof with two test accounts on
  `d@e`/drill accounts only (never owner computers).
- **Guards:** two-seat review; guest-security trailers if guest-security
  paths touched; no token/secret in logs/URLs/repo; human-only room rules
  and `@` inert test; account purge removes platform Matrix rows and
  deactivates home account; `scripts/check-autoradio-native-boundary` (no
  native crypto added); repo gates; existing Matrix SVs eval tests and
  `scripts/proofs/matrix-federation.sh --selftest`.

## 7. Verification, residuals and owner decisions

### 7.1 This document's verification

- Valid `Standing:` line, `./scripts/check-entries`,
  `./scripts/check-doc-standing`, and
  `GOTOOLCHAIN=go1.26.10 GOFLAGS=-mod=readonly ./scripts/check-goal-files`
  pass on this commit; working tree clean; commit subject ends
  `(green; rollback: revert)`; no push.

### 7.2 Named residuals (not silently omitted)

1. **Phone Matrix crypto host.** Slices 1–3 deliver desk/chat on the
   Exact phone app; Slice 4 delivers human rooms on the Scripta web/desktop
   client. iOS/Android Exact has no shipping WebAssembly/native-only-free
   hybrid crypto host today. A follow-up must bundle the signed hybrid
   crypto client (or port `CryptoPort`) without loading server code at
   launch; until then Rooms mode on the phone states the web client.
   This is a deliberate boundary, not a switch.
2. **Unreviewed crypto.** `packages/pqolm`/`matrix-crypto` are not
   audited; no user-facing "post-quantum" wording before audit. Hybrid room
   labels remain neutral.
3. **Matrix service VMs** are built but not deployed; deployment of
   `matrix-a`/`matrix-b`, the login JWT key pair, registration secret and
   DNS/Caddy `.well-known` are prerequisites to Slice 4's staging proof.
4. **Scripta backend removal** touches another repository; it must land in
   its own lane with its own tests after Choir routes are deployed.
5. **Reprompt warm-path latency and learning convergence** need staging
   measurements (Brier/accept rates per context); no hard-coded fallback
   text may return if the route is slow/offline (empty/cache only).
6. **Reader axis over `web-page`** keeps no swipe over embedded web
   content; only Reader story/texture pages get the article axis.

### 7.3 Owner decisions with safe defaults already taken

- D1 Axes per surface (Radio two-pane, Paper views, Shows five panes,
  Reader story neighbors) — default as written; no global page swipe.
- D2 Reprompt empty default when no learned line matches — default empty
  (`""`), never a literal placeholder.
- D3 Matrix rooms on Scripta web first; phone Rooms row truthful residual —
  default as written unless owner wants the bundled crypto host funded in
  Slice 4.
- D4 Desk target slugs from registered desks (`autoradio`, `management`,
  `research`, `texture`) — default as registered, no fixed client list.
