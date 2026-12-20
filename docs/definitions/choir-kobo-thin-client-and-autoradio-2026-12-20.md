---
definition_version: 7
readiness: executable
authority: 'owner direction 2026-12-20: Kobo is a thin client for Choir/Autoradio; consequential AI work, speech/TTS, Autoradio selection and learning stay in go-choir; two-way/multiway radio prompts enter the Autoradio desk on the listener''s Choir computer and generated speeches reach other agent-users once Autoradio learning is solid; keep the stock Kobo reader.'
review:
  reviewer: none (owner session direction; first slice is local WIP awaiting landing)
  frozen_ref: none
  verdict: none
  evidence_ref: docs/definitions/choir-kobo-thin-client-and-autoradio-2026-12-20.md
start:
  captured_at: 2026-12-20T06:40:00Z
  source:
    canonical_ref: 'go-choir origin/main 0599e3a77; Cobalt main 21f886352 with a goal_owned dirty worktree'
    deploy_identity: 'staging recorded at 0599e3a77 family; Kobo device N365 firmware 4.45.23655 had stripped ARM build deployed during spike, not yet a landed release'
  what_is_true_now:
    - 'The owner reports from the iPhone app: Autoradio plays stories one or more days old as if new, misses newer developments and angles, and older material occludes fresh material even when it is present.'
    - 'Root cause found in code: after K9 WM6 retired subjective 1-10 importance, the phone still ranked front candidates by the retired importance/source-count formula, ignored prominence, and sent no story dates to the desk prompt; the desk had no freshness rule.'
    - 'K9 WM6 multi-horizon prominence is read by frontrank/frontend/ask ranking, but no producer writes prominence into the front-importance scores file yet, so live front rows carry no prominence and use the recency fallback.'
    - 'Cobalt has a local Choir app with Autopaper sections, combined sources, story metadata, back/bar improvements; kobo-read/kobo-ui tests pass after removing an accidental top-bar inset regression; Cobalt/choir changes are uncommitted.'
    - 'TinyVoca ARMv7 was measured on Kobo at 0.40x realtime, ~143 MB RSS and a 24 MB binary; it is outside the Cobalt repo and must not return as the device TTS path.'
    - 'Podcast clip relocation by fingerprint needs one client-originated request with DAI attribution; Cobalt currently caps Task::Fetch at 4 MiB, too small for a ~7.5 MB +/-240 s window unless a streaming fetch-to-shelf primitive is added.'
    - 'No Kobo thin-client Autoradio API contract, server-side speech/audio cache, or two-way/multiway voice-to-desk distribution exists in go-choir yet.'
    - 'Owner ruled 2026-12-20: replace Cobalt with our own single Autoradio app, Autoradio 0 (a0), same UX as mobile: Simplex opens the viewpoints menu (apps/content pages, agents, people; fundamentally Textures in Exact), prompt bar opens a chatbox, dual voice modes, space for email appagent/shows/recording/distribution, and no broken back button.'
    - 'A first a0 shell exists in Cobalt branch a0-autoradio0 (commit b0c8595e4), is deployed as /mnt/onboard/.adds/cobalt/bin/kobo-a0, and the device start.sh now launches it instead of kobo-launcher. It owns its bottom bar and Back rows; it is not yet wired to the Choir computer programme/speech contract or tinier-voca.'
  worktrees:
    - path: /Users/wiz/Dev/go-choir
      status: dirty
      class: goal_owned
      owner: current session
      touch: goal_owned
      recovery: commit the freshness fix and this goal file on a lane or main with required tests, prompt parity and change-log entry
    - path: /Users/wiz/Dev/Cobalt
      status: dirty
      class: goal_owned
      owner: current session
      touch: goal_owned
      recovery: commit apps/choir and kobo-ui/kobo-read changes on a handoff branch; keep stock reader behavior
    - path: /Users/wiz/Dev/tiny-voca-cobalt-spike
      status: unknown
      class: generated_temp
      owner: spike experiment
      touch: forbidden
      recovery: leave in place; do not merge into Cobalt
    - path: /Users/wiz/Dev/tiny_voca_rust
      status: unknown
      class: other_agent_wip
      owner: TinyVoca experiment
      touch: forbidden
      recovery: leave in place; reference only
finish:
  deliver: 'A Kobo user opens Autoradio 0 (a0), our own single Autoradio app replacing Cobalt''s launcher/chrome, with the mobile UX on the device: a persistent bottom bar, Simplex viewpoints menu (apps/content pages, agents, people as Textures in Exact), prompt-bar chatbox, dual voice modes and explicit Back. The Choir computer supplies the Autoradio programme, queue and speech audio generated server-side; the device plays it without local TTS or AI, podcast clips relocate on-device only where attribution requires it, and voice prompts can enter the Autoradio desk on the listener''s Choir computer and later become generated speeches shared with other agent-users.'
  artifact: 'go-choir thin-client Autoradio program/queue/speech API and audio cache; Autoradio 0 (a0) single-app shell and device launcher replacement; Cobalt low-level runtime/allowlist support until fully replaced; verified Kobo device build; measured on-device clip relocation primitive; 2-way/multiway radio desk input/distribution contract and working flow; review/CI/deploy/device receipts and change-log entries.'
  acceptance:
    - action: 'run the iPhone Autoradio tests and inspect a programme request: the candidate list is fresh-first, carries updated_at, and the prompt shows date/relative age plus freshness rules'
      proves: 'old stories no longer outrank fresh news or reach the desk without their age in the iPhone Autoradio path'
      evidence_class: local tests + fixture/prompt inspection + deployed staging proof
    - action: 'on Kobo, open Choir and play an Autoradio programme supplied by the Choir computer; verify speech is fetched from the server, no TinyVoca/local synthesis code is linked, and the stock Kobo reader is unchanged'
      proves: 'Kobo is a thin client that plays server-generated Autoradio audio with the stock reader preserved'
      evidence_class: device proof on N365 + binary/capability inspection + tests
    - action: 'trigger a podcast clip on Kobo and verify one client-originated fetch window, fingerprint relocation to exact cut bytes, reuse of the fetched tail for Keep listening, and measured ARMv7 CPU/latency'
      proves: 'on-device media relocation meets DAI attribution without exceeding the device fetch/memory budget'
      evidence_class: device measurement + network/byte trace
    - action: 'send a voice prompt to the listener''s Choir computer Autoradio desk, verify the desk processes it and, after Autoradio learning is solid, a generated speech is delivered to another agent-user'
      proves: 'two-way/multiway radio works through the Autoradio desk without a chat UI on Kobo'
      evidence_class: staging end-to-end proof + device receipt
  rollback: 'Docs/goal changes revert by git revert. Each code station lands independently with its mutation-class review and can be reverted by git revert; additive API endpoints and audio cache files are safe to leave or delete; Cobalt changes stay on the fork branch until handoff, and deployed device builds can be replaced by the prior known-good package.'
  landing:
    required: true
    environment: staging
    required_receipts: [pushed_commit, ci, deploy, environment_identity, deployed_acceptance]
value:
  better_means: 'A listener on Kobo hears fresh, correctly aged Autoradio programming generated and learned on their Choir computer, can later steer the desk by voice from other devices, and shares generated speech with other agent-users without turning Kobo into a chat app or loading heavy local models.'
  goodharting_would_be: 'Calling local synthesis or on-device AI a thin client; playing cached old stories as current; pretending a device test without server audio is complete; keeping clip relocation server-side and losing DAI attribution; presenting chat boxes instead of the Autoradio desk; or shipping a fork that breaks the stock Kobo reader.'
homotopy:
  realism_axis: 'Freshness fix in the live iPhone desk path -> server-side programme/queue/speech contract on go-choir -> thin Kobo client playing real server audio -> measured on-device clip relocation -> two-way/multiway voice prompts and speech distribution across agent-users.'
boundaries:
  mutation_class: 'orange (Autoradio ranking/API/prompt, Kobo client, server audio cache); red where clipboard/audio distribution or cross-user speech delivery touches identity/distribution boundaries'
  authority_sources:
    - 'Owner direction 2026-12-20 (Kobo thin client, server-side Autoradio/TTS/learning, 2-way/multiway radio, Autoradio learning gate for distribution)'
    - 'Owner report 2026-12-20 on old stories in the iPhone Autoradio app'
    - 'CLAUDE.md (Exact/shared first, mutation classes, review seats, proof and change log)'
    - 'Cobalt/AGPL fork and stock-reader preservation constraint'
  must_preserve:
    - 'Consequential AI, TinyVoca/TTS, Autoradio selection/DJ/learning and shared ontology stay server-side in go-choir; only DAI-required media fetching/relocation runs on the Kobo client.'
    - 'Kobo remains touch-only and has no chat app; interaction is the Autoradio desk, voice prompts routed into it, and generated speech.'
    - 'The stock Kobo reader app continues to work unchanged.'
    - 'Two-way/multiway speech distribution to other agent-users waits until Autoradio learning is solid.'
    - 'Never play a story as new without its true age; fresher developments and angles must not be occluded by old material.'
    - 'Podcast clip relocation uses one request from the listener''s IP with exact fingerprint cut bytes and tail reuse for Keep listening.'
    - 'No TinyVoca or local audio playback/synthesis code returns to the Cobalt repo.'
  excluded:
    - 'Putting voice chat, a general chat app, or local LLM/TTS on Kobo'
    - 'Shipping the TinyVoca Cobalt spike into the fork'
    - 'Android Autoradio parity (still parked)'
    - 'Auto-posting generated speeches to other agent-users before Autoradio learning is solid'
  protected_surfaces:
    - 'go-choir Autoradio programme/turn contracts and listener learning records'
    - 'Kobo device credential/policy allowlist and Cobalt stock reader'
    - 'Cross-user identity and speech distribution boundary'
    - 'DAI attribution/fingerprint clip cut boundary'
stations:
  - id: S0
    name: Fix iPhone Autoradio old-story occlusion and freshness contract
    scope: 'Mobile front ranking mirrors prominence/recency (never retired importance), radio orders today''s news before older stories, candidates carry updated_at, server prompt shows date/relative age and explicit freshness rules; tests and change-log entry.'
    class: orange
    review: one seat
    depends_on: []
    carrier: branch fix/autoradio-freshness-2026-12-20 commit d77416812 (local, not landed)
    status: working
  - id: S1
    name: Close Cobalt Choir handoff and Kobo tests
    scope: 'Keep apps/choir thin, fix kobo-read/kobo-ui regressions, run kobo-read/kobo-ui/kobo-protocol/kobod/kobo-choir tests, preserve stock reader, and commit the fork state on a handoff branch.'
    class: orange
    review: one seat
    depends_on: []
    carrier: branch choir-handoff-2026-12-20 commit 7b4bba79b (local, not pushed)
    status: landed
  - id: S2
    name: Add go-choir thin-client Autoradio programme/queue/speech API
    scope: 'Expose a Kobo-suitable programme/queue contract and server-side speech/audio generation/cache endpoint; keep selection, DJ writing, TTS and learning server-side; document payload limits and streaming/queue format.'
    class: orange
    review: one seat
    depends_on: [S0]
    carrier: none yet
    status: pending
  - id: S3
    name: Wire Cobalt Choir thin client to the server audio/queue API
    scope: 'Add policy credential allowlist routes, fetch/play server speech and programme state on Kobo, remove local synthesis/playback assumptions, and prove playback on the N365 with the stock reader preserved.'
    class: orange
    review: one seat
    depends_on: [S1, S2]
    carrier: none yet
    status: pending
  - id: S4
    name: Build and measure Kobo on-device podcast clip relocation primitive
    scope: 'Add a single-response streaming fetch-to-shelf primitive beyond the 4 MiB Task::Fetch cap, wire fingerprint relocation for exact cut bytes and tail reuse, and benchmark ARMv7 CPU/memory; hold wiring if it fails the device budget.'
    class: orange
    review: one seat
    depends_on: [S3]
    carrier: none yet
    status: pending
  - id: A0
    name: Autoradio 0 (a0) single-app shell replacing Cobalt chrome
    scope: 'Replace Cobalt launcher/chrome with our own single Autoradio app: persistent bottom bar (Simplex viewpoints menu, prompt-bar chatbox, dual voice modes), explicit large Back rows instead of the broken runtime back, viewpoints for apps/content/agents/people as Textures in Exact, and reserved spaces for Mail appagent, Shows, recording and distribution.'
    class: orange
    review: one seat
    depends_on: []
    carrier: Cobalt branch a0-autoradio0 commit b0c8595e4 (local; device start.sh updated to kobo-a0 95a676bb8e5d8d4b54e6b55de64db794f7a6b00a7a7da453a34c999c750f2d36)
    status: working
  - id: T0
    name: Unify every viewpoint as a Texture in Exact (content, code and data by identity)
    scope: 'Lift notebook, email appagent, shows, agents, people, apps and pages into one Texture model: a revision carries a typed Exact contract and/or document plus bindings to live state; a0 renders an on-device safe projection (Exact subset or precompiled screen DSL/text fallback) keyed by the same Texture revision identity. Define whether Email is a Texture contract over mailbox records/thread Textures, with drafts/send owned by the Mail appagent and privacy/capability filters; no app-vs-document type split.'
    class: orange
    review: one seat
    depends_on: [A0]
    carrier: none yet
    status: pending
  - id: S5
    name: Two-way/multiway radio voice prompts and speech distribution
    scope: 'Design and land voice-prompt intake into the Autoradio desk on the listener''s Choir computer and, after Autoradio learning is solid, distribute generated speeches to other agent-users; no chat UI on Kobo.'
    class: red
    review: two seats
    depends_on: [S2, S3]
    carrier: none yet
    status: pending
decisions_for_the_owner:
  - id: D1
    question: 'After the freshness fix, which Kobo slice comes first: server-side programme/speech API or on-device clip relocation?'
    why: 'Clip relocation is device-risky and capped by 4 MiB fetch today; a server audio path proves the thin client sooner.'
    options: 'server programme/speech API first; clip relocation first; both in parallel'
    default: 'server programme/speech API first, clip relocation contained behind its own station and untouched until fetch/benchmark pass'
  - id: D2
    question: 'Should Kobo have any microphone input, or should voice prompts enter the Autoradio desk from other signed-in devices first?'
    why: 'Owner dislikes voice chat on Kobo, while two-way/multiway radio still needs voice prompts into the desk.'
    options: 'Kobo playback/touch only and prompts from other devices/agent-users; add push-to-talk on Kobo later; full voice input now'
    default: 'Kobo remains playback/touch only; prompts enter from other authenticated clients into the same Autoradio desk'
  - id: D3
    question: 'Where should the Cobalt fork lands: fork handoff branch only, or upstream PR for toolbar/back/top-bar improvements?'
    why: 'The fork is AGPL and owner is open to upstreaming UI changes, but stock reader preservation and handoff must not wait on upstream.'
    options: 'handoff branch now and optional upstream PR later; upstream PR first; fork-only permanently'
    default: 'commit on a fork handoff branch first; open a clean upstream PR only after tests and stock-reader proof'
owner_rulings:
  - on: 2026-12-20
    decision: all viewpoints are Textures with Exact code/data identity
    said: 'my notebook is/should be a texture. only reason it isnt is because it doesnt want a text-based format. but no matter. we uplift all textures to exact code. that we render on-device. or, we can precompile it to text or another api/dsl. the question is, is email a texture? that would be cool, if all apps/pages/agents can be done in the same language as the content. thats a read code/data isomorphism by identity'
    read_as: 'Do not split app code from document data by type: every viewpoint (notebook, email, shows, agents, people, apps, pages) is a Texture revision with one identity carrying render contract and state bindings. On-device a0 renders the same revision through an Exact subset or a precompiled screen DSL/text projection cached by revision hash; Email appagent is a Texture contract over mail records/thread views with Mail-owned drafts/send and viewer-scoped privacy.'
  - on: 2026-12-20
    decision: replace Cobalt with Autoradio 0 (a0)
    said: 'ok. cobalt loads. some improvements. but fundamentally its rocky terrain. we have to go lower level. replace cobalt with our own. just the autoradio app. call it autoradio 0 (a0). same ux as mobile. simplex button opens menu, yielding viewpoints. apps/content pages but also agents and people; fundamentally, textures in exact. prompt bar opens chatbox. dual voice modes. space to add email appagent and shows and more, as well as potential for recording and distributing perspectives and viewpoints. basically, we cant abide the broken back button. we need to serve the best ux the device permits.'
    read_as: 'Cobalt launcher/chrome is replaced by one Autoradio app (a0) with its own navigation and bottom bar; Simplex opens viewpoints (Textures in Exact across apps/content/agents/people), prompt bar opens chatbox, dual voice modes, spaces for email appagent/shows/recording/distribution, and no forced runtime Back. Local tinier-voca/model work will earn hardware credits and published perspectives earn source rewards.'
  - on: 2026-12-20
    decision: old-story playback issue
    said: 'no, issues with playing old stories is from the iphone app. that is, autoradio plays a news story that is 1 or more days old as though its new, and misses newer developments and angles. often, even though such info is there, just occluded by so much old info'
    read_as: 'The defect is live Autoradio selection/presentation on iPhone: old stories are treated as fresh and crowd out newer developments; fix ranking, candidate age metadata and desk prompt freshness rules.'
now:
  status: working
  slice: 'S0 freshness fix committed locally at d77416812 (bun 105 pass; focused Go tests pass; not yet reviewed/deployed). Cobalt handoff is clean at 7b4bba79b; A0 shell committed on a0-autoradio0 at b0c8595e4 (kobo-a0 5 tests, kobo-cli 1171 pass), deployed to N365 as kobo-a0 and device start.sh now launches it; Cobalt start-cobalt.sh remains as rollback. a0 is a validated UI shell: viewpoints/chatbox/dual voice modes/Back rows are local, with Choir-computer programme/speech and tinier-voca still pending. Full handoff report in Cobalt HANDOFF.md. Next: review/land freshness fix, wire a0 to the S2 server programme/speech API, and test on device.'
  source_ref: 'go-choir fix/autoradio-freshness-2026-12-20 behavior commit d77416812 (base origin/main 0599e3a77); Cobalt a0-autoradio0 4b57bbac6 (HANDOFF.md; code b0c8595e4, stacked on choir-handoff-2026-12-20 7b4bba79b from 21f886352)'
  deploy_identity: 'go-choir staging unchanged (local commit d77416812 only); Kobo N365: kobod 6b09da7a0f53b975b290fc28ba49df77bc96bf419e1ab09efd62146e6d7871b8 (device-write), kobo-a0 95a676bb8e5d8d4b54e6b55de64db794f7a6b00a7a7da453a34c999c750f2d36, device start.sh launches kobo-a0 (start-cobalt.sh kept for rollback), menu label Autoradio 0'
  candidate:
    id: K17-C1
    state: rehearsing
    ref: 'go-choir d77416812 / Cobalt a0-autoradio0 b0c8595e4'
    base: 'go-choir 0599e3a77; Cobalt 21f886352'
    digest: none
    scope:
      - 'internal/agentcore/api_autoradio_programme*.go'
      - 'internal/appdesk/firstparty_prompts/autoradio_programme.md'
      - 'mobile/AutoradioLab/paper-model.ts'
      - 'mobile/AutoradioLab/radio-writer.ts'
      - 'mobile/AutoradioLab/radio-bridge.ts'
      - 'crates/kobo-ui/src/lib.rs'
      - 'crates/kobo-read/src/lib.rs'
      - 'apps/choir/'
  conjecture:
    id: K17-C1
    calibration_claim: none yet (precommit before the first deployed behaviour proof)
    claim: 'Fixing phone ranking to the live prominence/recency rule, ordering today''s news first, and giving the desk exact candidate ages with freshness rules stops old stories being played as new; a thin Kobo client fed by server-side programme and speech audio remains responsive without local TTS/AI.'
    test: 'iPhone/bun ranking and prompt tests plus a deployed staging programme request showing fresh-first dated candidates; then Kobo device playback of server speech and measured clip-relocation budget.'
    edge: missing_oracle
    delta_o: 'Inspect real staging programme requests and listener-visible output for dated candidates, then measure Kobo server-audio latency and clip relocation CPU/bytes on the N365.'
    scope_if_supported: 'Fresh-aware Autoradio ranking/prompting and server-side thin Kobo playback contract.'
    status: testing
    evidence_refs:
      - 'local bun tests 105 pass for paper/radio-writer/listening/front-fill/never-waits/resume'
      - 'focused go tests internal/agentcore and internal/appdesk pass'
      - 'Cobalt kobo-read 190, kobo-ui 523, kobo-protocol 182, kobod 298 pass'
  decision:
    what: 'Keep Kobo thin and server-side Autoradio/TTS; first close the old-story freshness defect and Cobalt handoff tests, then build the server program/speech contract.'
    kind: architecture
    status: settled
    evidence_ref: docs/definitions/choir-kobo-thin-client-and-autoradio-2026-12-20.md
    owner_ratification_ref: owner direction 2026-12-20
  belief:
    believed_state: 'Old-story occlusion is fixed in local d77416812 but not reviewed/landed/deployed. Cobalt is replaced on N365 by our single Autoradio app a0 (b0c8595e4, deployed kobo-a0; start-cobalt.sh rollback): it owns the UX with no runtime back, a persistent Simplex/Ask/voice bar, viewpoint menu, chatbox and explicit Back rows. Its content/voice is still local placeholder data; no server thin-client programme/speech API exists yet.'
    main_uncertainty: 'Whether a0''s e-ink UX reads well on device and how the Simplex menu/chatbox/dual voice modes map onto real Choir-computer programmes, server speech and tinier-voca; plus staging old-story behavior and Kobo clip-relocation limits.'
    next_observation: 'Open Autoradio 0 on N365 and inspect the real screens; then wire a0 to the S2 server programme/speech API and review/land d77416812 with staging proof.'
  blocker_or_risk: 'Need review/landing before claiming deployed fix; WM6 prominence has no producer writing front scores yet, so live ranking relies on recency fallback; a0 is a shell with local placeholder content/voice, not yet wired to the Choir computer or tinier-voca; Kobo clip relocation needs a streaming fetch primitive and measured CPU budget.'
  next_action: 'Verify a0 on the device (menu, viewpoints, chatbox, voice toggle, Back), then implement S2 server programme/queue/speech API and connect A0 to it; get one-seat review for d77416812.'
receipts: []
---

# K17 — Kobo thin client and two-way Autoradio

Standing: governing | kind: wanted | settled-by: owner direction 2026-12-20

Build the Kobo into a thin client for Choir/Autoradio while keeping consequential
AI, speech synthesis, Autoradio selection/DJ/learning and shared ontology state in
go-choir. The iPhone old-story defect is the first slice: Autoradio must lead with
fresh news and show the age of every candidate instead of letting old, heavily
sourced stories occlude newer developments.

## Thin-client boundary

- Kobo fetches and plays server-generated programme/queue/speech audio; no chat app
  and no local TinyVoca/TTS/AI.
- On-device media work is limited to what DAI attribution requires: one
  listener-IP fetch for podcast clip relocation, exact fingerprint cut, tail reuse.
- Two-way/multiway radio routes voice prompts into the Autoradio desk on the
  listener's Choir computer; generated speeches go to other agent-users only once
  Autoradio learning is solid.
- The stock Kobo reader stays intact; Cobalt fork changes stay on a handoff branch.
