---
definition_version: 7
readiness: executable
authority: 'owner direction 2026-12-20: Kobo is a thin client for Choir/Autoradio; consequential AI work, speech/TTS, Autoradio selection and learning stay in go-choir; two-way/multiway radio prompts enter the Autoradio desk on the listener''s Choir computer and generated speeches reach other agent-users once Autoradio learning is solid; keep the stock Kobo reader. Owner overnight direction 2026-12-20: make the Kobo as useful as possible with the Choir platform, anchored on Autopaper as a physical newspaper (real content, waking up without surveillance media); the thinner the client the better; accept ads rather than skip them; podcast time matching may use the production deterministic 8-band spectral fingerprint locator on device (no neural voice model needed, no ad detection).'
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
    - 'Cobalt has a local Choir app (kobo-choir) with Autopaper sections, combined sources, story metadata, back/bar improvements; kobo-read/kobo-ui tests pass after removing an accidental top-bar inset regression; Choir app changes are committed on Cobalt choir-handoff-2026-12-20 at 7b4bba79b (local, unpushed). The spike proved it reads real Autopaper and Choir computer files over HTTPS on N365.'
    - 'TinyVoca ARMv7 was measured on Kobo at 0.40x realtime, ~143 MB RSS and a 24 MB binary; it is outside the Cobalt repo and must not return as the device TTS path.'
    - 'Podcast clip relocation by fingerprint needs one client-originated request with DAI attribution; Cobalt currently caps Task::Fetch at 4 MiB, too small for a ~7.5 MB +/-240 s window unless a streaming fetch-to-shelf primitive is added.'
    - 'No Kobo thin-client Autoradio API contract, server-side speech/audio cache, or two-way/multiway voice-to-desk distribution exists in go-choir yet.'
    - 'Owner ruled 2026-12-20: replace Cobalt with our own single Autoradio app, Autoradio 0 (a0), same UX as mobile: Simplex opens the viewpoints menu (apps/content pages, agents, people; fundamentally Textures in Exact), prompt bar opens a chatbox, dual voice modes, space for email appagent/shows/recording/distribution, and no broken back button. This a0 presentation shell was later discarded as a product surface (see below).'
    - 'A first a0 shell exists in Cobalt branch a0-autoradio0 (commit b0c8595e4) and the KOReader a0.koplugin was installed, but both were presentation-only with no real content/network/voice and trapped the device; on 2026-12-20 the owner discarded them. The KOReader a0.koplugin and 2-a0-autostart.lua were removed from N365 over USB; KOReader remains installed as a normal reader.'
    - 'On 2026-12-20 the device Cobalt start.sh and NickelMenu label were changed over USB to present the real Choir/Autopaper app kobo-choir directly (kobod 6b09da7a..., kobo-choir 278de1ed...); start-cobalt.sh remains the old-launcher rollback. Device journal shows kobo-choir drawing real content screens (227/102/77 screens in Dec 20 sessions).'
    - 'Owner overnight direction 2026-12-20: make the Kobo as useful as possible with the Choir platform; the proven Autopaper-on-Kobo spike is already worthwhile as a physical newspaper read first thing in the morning instead of surveillance media; cherish N365 now and scale e-ink hardware later; the thinner the client, the better.'
    - 'Owner ruling 2026-12-20: do not skip ads; an ad or two is fine here and there; prefer more content with some ads over less/worse content or excess resource utilization to skip ads.'
    - 'Peer sync 2026-12-20: S0 freshness fix was reviewed (Seat 1 DeepSeek CLEAR), CI-verified and landed on origin/main at 67ce8fae5; K17 goal file landed at 946a9bc30. The main orchestrator is folding this branch''s latest K17 rulings + S0 landed status into origin/main and renaming the campaign to docs/definitions/choir-campaign.md.'
    - 'Peer technical correction 2026-12-20: podcast clip time matching does NOT need a neural voice model on the 512 MB Kobo. The production locator (internal/podcastfp, ClipLocator.swift, fixture podcast-clip-fingerprint-v1.json) is a deterministic 8-band spectral fingerprint (80 bytes/sec, zero ML weights, <10 MB streaming RAM, ~150 ms on ARMv7) that finds exact head/tail clip bounds in the single client-originated fetch; it does not detect or skip ads. V0 is therefore re-scoped to reuse this locator, not build a voice model.'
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
  deliver: 'A Kobo user wakes the device and reads a real, current Autopaper as a physical newspaper — front page, sections, story reading, sources, refresh — served over HTTPS from the Choir computer by a thin client with no local AI/TTS, and can play a server-generated Autoradio programme/queue/speech with the stock Kobo reader preserved. The device stays as thin as possible; podcast clips relocate on-device only where attribution requires it, using the deterministic 8-band spectral fingerprint locator for exact head/tail time bounds (no neural voice model); ads are tolerated rather than skipped; voice prompts can enter the Autoradio desk on the listener''s Choir computer and later become generated speeches shared with other agent-users.'
  artifact: 'Autopaper-first Kobo surface with real current content (existing Cobalt kobo-choir app extended or replaced); go-choir thin-client Autoradio program/queue/speech API and audio cache; Cobalt low-level runtime/allowlist support; verified Kobo device build; measured on-device clip relocation primitive reusing internal/podcastfp deterministic fingerprint locator; 2-way/multiway radio desk input/distribution contract and working flow; review/CI/deploy/device receipts and change-log entries.'
  acceptance:
    - action: 'on Kobo N365, open the device menu entry and read a current Autopaper front page, at least one section, a story and a source over Wi-Fi from the Choir computer; verify refresh, clear Back/exit, and that the stock Kobo reader still starts after the session ends'
      proves: 'the Kobo is immediately useful as a physical newspaper with real content, no placeholder shell, and the stock reader preserved'
      evidence_class: device proof on N365 + live content request + stock-reader check
    - action: 'run the iPhone Autoradio tests and inspect a programme request: the candidate list is fresh-first, carries updated_at, and the prompt shows date/relative age plus freshness rules'
      proves: 'old stories no longer outrank fresh news or reach the desk without their age in the iPhone Autoradio path'
      evidence_class: local tests + fixture/prompt inspection + deployed staging proof
    - action: 'on Kobo, open Choir and play an Autoradio programme supplied by the Choir computer; verify speech is fetched from the server, no TinyVoca/general local synthesis code is linked, and the stock Kobo reader is unchanged'
      proves: 'Kobo is a thin client that plays server-generated Autoradio audio with the stock reader preserved'
      evidence_class: device proof on N365 + binary/capability inspection + tests
    - action: 'trigger a podcast clip on Kobo and verify one client-originated fetch window, fingerprint relocation to exact cut bytes, reuse of the fetched tail for Keep listening, and measured ARMv7 CPU/latency'
      proves: 'on-device media relocation meets DAI attribution without exceeding the device fetch/memory budget'
      evidence_class: device measurement + network/byte trace
    - action: 'send a voice prompt to the listener''s Choir computer Autoradio desk, verify the desk processes it and, after Autoradio learning is solid, a generated speech is delivered to another agent-user'
      proves: 'two-way/multiway radio works through the Autoradio desk without a chat UI on Kobo'
      evidence_class: staging end-to-end proof + device receipt
  rollback: 'Docs/goal changes revert by git revert. Each code station lands independently with its mutation-class review and can be reverted by git revert; additive API endpoints and audio cache files are safe to leave or delete; Cobalt changes stay on the fork branch until handoff, and deployed device builds can be replaced by the prior known-good package; device start.sh rollback to the old launcher is start-cobalt.sh or a reboot to the stock reader.'
  landing:
    required: true
    environment: staging
    required_receipts: [pushed_commit, ci, deploy, environment_identity, deployed_acceptance]
value:
  better_means: 'The owner wakes up to a physical newspaper on the Kobo — fresh, real Autopaper content from the Choir computer — instead of surveillance media, and later hears fresh, correctly aged Autoradio programming generated and learned on that computer, can steer the desk by voice from other devices, and shares generated speech with other agent-users without turning Kobo into a chat app or loading heavy local models.'
  goodharting_would_be: 'Calling local synthesis or on-device AI a thin client; playing cached old stories as current; pretending a device test without server audio is complete; keeping clip relocation server-side and losing DAI attribution; presenting placeholder screens or chat boxes instead of real Autopaper and the Autoradio desk; spending device/server resources skipping ads or trading content away for ad-free playback; building or invoking a neural voice model for podcast time matching when the deterministic fingerprint locator suffices; using the locator to detect or skip ads; or shipping a fork that breaks the stock Kobo reader.'
homotopy:
  realism_axis: 'Real Autopaper physical newspaper on Kobo over HTTPS -> freshness fix in the live iPhone desk path -> server-side programme/queue/speech contract on go-choir -> thin Kobo client playing real server audio -> measured on-device clip relocation with deterministic fingerprint locator -> two-way/multiway voice prompts and speech distribution across agent-users.'
boundaries:
  mutation_class: 'orange (Autoradio ranking/API/prompt, Kobo client, server audio cache); red where clipboard/audio distribution or cross-user speech delivery touches identity/distribution boundaries'
  authority_sources:
    - 'Owner direction 2026-12-20 (Kobo thin client, server-side Autoradio/TTS/learning, 2-way/multiway radio, Autoradio learning gate for distribution)'
    - 'Owner overnight direction 2026-12-20 (Autopaper physical newspaper anchor, thin client, ads not skipped; podcast time matching clarified by peer sync 2026-12-20 as the existing deterministic fingerprint locator, not a neural voice model)'
    - 'Peer sync 2026-12-20 from the main Choir orchestrator (production podcast fingerprint locator internal/podcastfp + ClipLocator.swift; S0 landed at 67ce8fae5; campaign rename/fold in flight)'
    - 'Owner report 2026-12-20 on old stories in the iPhone Autoradio app'
    - 'CLAUDE.md (Exact/shared first, mutation classes, review seats, proof and change log)'
    - 'Cobalt/AGPL fork and stock-reader preservation constraint'
  must_preserve:
    - 'Consequential AI, TinyVoca/TTS, Autoradio selection/DJ/learning and shared ontology stay server-side in go-choir; only DAI-required media fetching/relocation and the deterministic 8-band spectral fingerprint locator run on the Kobo client; no neural voice model.'
    - 'Kobo remains touch-only and has no chat app; interaction is the Autoradio desk, voice prompts routed into it, and generated speech.'
    - 'Autopaper-first: the Kobo''s first job is a real physical newspaper with current content; no placeholder-only product surface and no surveillance-media feed.'
    - 'Thinness is a feature: prefer server data/rendering/selection/audio and on-device fetch/display/playback; cherish N365 now and scale e-ink hardware later without breaking it.'
    - 'The stock Kobo reader app continues to work unchanged.'
    - 'Two-way/multiway speech distribution to other agent-users waits until Autoradio learning is solid.'
    - 'Never play a story as new without its true age; fresher developments and angles must not be occluded by old material.'
    - 'Podcast clip relocation uses one request from the listener''s IP with exact fingerprint cut bytes, deterministic 8-band spectral fingerprint locator for head/tail time bounds, and tail reuse for Keep listening; the locator has zero ML weights and is not an ad detector/skipper.'
    - 'No TinyVoca, local LLM/TTS/chat/synthesis or neural voice model returns to the Cobalt repo; reuse the production deterministic fingerprint locator (internal/podcastfp / ClipLocator.swift fixture podcast-clip-fingerprint-v1.json) for podcast time matching.'
    - 'No ad skipping: tolerate an ad or two; prefer more/better content with ads over less/worse content or spending device/server resources detecting or removing ads.'
  excluded:
    - 'Putting voice chat, a general chat app, or local LLM/TTS/neural voice model on Kobo'
    - 'Building a new on-device voice model for podcast time matching when the production deterministic fingerprint locator already suffices'
    - 'Using the fingerprint locator for ad detection or skipping, or spending excess device/server resource to detect or avoid ads'
    - 'Shipping the TinyVoca Cobalt spike into the fork'
    - 'Reviving the discarded presentation-only a0 shell or KOReader a0.plugin as the product surface'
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
    carrier: 'landed on origin/main 67ce8fae5 (Seat 1 DeepSeek CLEAR, Security-Effect: none, lane CI 50602079246 31/31 green, Main CI 50603278341; local branch commit d77416812)'
    status: landed
  - id: S1
    name: Close Cobalt Choir handoff and Kobo tests
    scope: 'Keep examples/choir thin, fix kobo-read/kobo-ui regressions, run kobo-read/kobo-ui/kobo-protocol/kobod/kobo-choir tests, preserve stock reader, and commit the fork state on a handoff branch.'
    class: orange
    review: one seat
    depends_on: []
    carrier: branch choir-handoff-2026-12-20 commit 7b4bba79b (local, not pushed)
    status: landed
  - id: P0
    name: Make the Kobo an Autopaper-first physical newspaper with real content
    scope: 'Open directly into the existing real Choir/Autopaper thin app (Cobalt kobo-choir) or a slimmer successor: current Autopaper front page, sections, story reading, related/sources, refresh, clear Back/exit, credential setup; keep the real HTTPS content path and remove placeholder surfaces; keep local AI/TTS out; preserve stock Kobo reader. Optimise the physical-newspaper morning experience: fast wake/open, readable typography and pagination, fresh content over Wi-Fi, no surveillance-media feed.'
    class: orange
    review: one seat
    depends_on: [S1]
    carrier: 'Cobalt kobo-choir 278de1ed7b70f95a546d953df87ff9600cdb7f3c1c108bb1eb4db0762e6c0223 on N365; device start.sh and NickelMenu present kobo-choir directly; a0/KOReader presentation removed 2026-12-20'
    status: working
  - id: S2
    name: Add go-choir thin-client Autoradio programme/queue/speech API
    scope: 'Expose a Kobo-suitable programme/queue contract and server-side speech/audio generation/cache endpoint; keep selection, DJ writing, TTS and learning server-side; document payload limits and streaming/queue format.'
    class: orange
    review: one seat
    depends_on: [S0]
    carrier: none yet
    status: pending
  - id: S3
    name: Wire the Kobo Choir thin client to the server audio/queue API
    scope: 'Add policy credential allowlist routes, fetch/play server speech and programme state on the Autopaper-first Kobo app, remove local synthesis/playback assumptions, and prove playback on the N365 with the stock reader preserved.'
    class: orange
    review: one seat
    depends_on: [P0, S2]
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
  - id: V0
    name: Reuse production deterministic fingerprint locator for podcast clip time matching
    scope: 'Wire the existing production 8-band spectral fingerprint locator (internal/podcastfp, ClipLocator.swift, fixture podcast-clip-fingerprint-v1.json; 80 bytes/sec, zero ML weights, <10 MB streaming RAM, ~150 ms target on ARMv7) on the Kobo for exact head/tail clip time bounds within the single client-originated fetch, instead of building an on-device voice model. Keep synthesis, selection, DJ and learning server-side; hold wiring if the device fetch/CPU/memory budget fails; never use the locator for ad detection or skipping.'
    class: orange
    review: one seat
    depends_on: [S3, S4]
    carrier: existing internal/podcastfp + ClipLocator.swift + fixture on origin/main (device wiring none yet)
    status: pending
  - id: A0
    name: Autoradio 0 (a0) single-app shell replacing Cobalt chrome
    scope: 'SUPERSEDED 2026-12-20: presentation-only shell discarded by the owner as a product surface after it trapped the device; do not extend. Historical record of the mobile-UX shell experiment.'
    class: orange
    review: one seat
    depends_on: []
    carrier: Cobalt branch a0-autoradio0 commit b0c8595e4 (local; kobo-a0 binary remains on N365 as discarded fallback only)
    status: superseded
  - id: T0
    name: Unify every viewpoint as a Texture in Exact (content, code and data by identity)
    scope: 'Lift notebook, email appagent, shows, agents, people, apps and pages into one Texture model: a revision carries a typed Exact contract and/or document plus bindings to live state; the Kobo client renders an on-device safe projection (Exact subset or precompiled screen DSL/text fallback) keyed by the same Texture revision identity. Define whether Email is a Texture contract over mailbox records/thread Textures, with drafts/send owned by the Mail appagent and privacy/capability filters; no app-vs-document type split.'
    class: orange
    review: one seat
    depends_on: [P0]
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
    why: 'Clip relocation is device-risky and capped by 4 MiB fetch today; a server audio path proves the thin client sooner; the owner has anchored the Kobo on Autopaper-first real content; the existing deterministic fingerprint locator already covers podcast time matching without a neural model.'
    options: 'Autopaper-first real-content surface (P0) now, then server programme/speech API; clip relocation first; both in parallel'
    default: 'Autopaper-first real-content surface (P0) now, then server programme/speech API, clip relocation contained behind its own station and untouched until fetch/benchmark pass'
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
  - id: D4
    question: 'What replaces the discarded a0/KOReader presentation as the Kobo product surface tonight?'
    why: 'The owner discarded presentation-only shells and wants the Kobo as useful as possible, Autopaper-first, with real content from the proven spike.'
    options: 'present the real kobo-choir/Autopaper app directly now and evolve it into the thin Choir surface; restore Cobalt launcher; build a new shell'
    default: 'present real kobo-choir directly now (already set on N365) and evolve it into the Autopaper-first thin Choir surface; keep start-cobalt.sh/launcher and reboot rollback'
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
  - on: 2026-12-20
    decision: overnight mission — Kobo as useful as possible, Autopaper physical newspaper anchor, thin client
    said: 'connected. i do want to make this kobo as useful as can be given the choir platform. thats our overnight mission, which will be executed by the choir orchestrator''s subagents. the spike proved that we can easily get autopaper running. thats already worth something. its the physical newspaper. its me waking up and not using surveillance media first thing. of course we will scale hardware of the eink, but this is what we have today, and we cherish it. indeed, the more thinly we can run choir, the better. it seems we do need some on-device voice model to do podcast time matching.'
    read_as: 'Make the actual N365 useful tonight under the Choir orchestrator''s subagents: start from the proven real Autopaper HTTPS spike (kobo-choir) as a physical newspaper for the morning instead of surveillance media; keep the client as thin as possible and scale e-ink hardware later. The owner raised podcast time matching; peer sync 2026-12-20 clarified that the production deterministic 8-band fingerprint locator already does this on device with zero ML weights, so no neural voice model is needed. Everything else (AI, synthesis, selection, DJ, learning) stays on the Choir computer.'
  - on: 2026-12-20
    decision: do not skip ads
    said: 'but one thing came to mind. we dont need to, we really should consider not to, skipping ads. an ad or two isnt the worst thing here or there. rather get more content with some ads than less/worse content -- or excess resource utilization -- to skip ads'
    read_as: 'Ads are tolerated by design. Do not build ad-skipping or spend device/server compute detecting/removing ads; prefer more and better content with an ad or two over less/worse content or excess resource use.'
now:
  status: working
  slice: 'Overnight mission set: make N365 as useful as possible, Autopaper-first. On 2026-12-20 the discarded KOReader a0.koplugin and 2-a0-autostart.lua were removed from the device over USB; Cobalt start.sh and the NickelMenu label now launch the real Choir/Autopaper app kobo-choir directly (Autopaper + Choir computer files over HTTPS), replacing the discarded kobo-a0 presentation shell. P0 is working from the proven spike; S0 freshness fix landed on origin/main at 67ce8fae5 (reviewed, CI green, Main CI deploying to staging); K17 goal file landed at 946a9bc30; peer is folding this branch''s K17 rulings into origin/main and renaming campaign to choir-campaign.md. No server thin-client Autoradio programme/speech API or device audio playback yet.'
  source_ref: 'origin/main 67ce8fae5 (S0 landed) + 946a9bc30 (K17 goal file); local branch fix/autoradio-freshness-2026-12-20 docs commits c9b250b83/4ed888f31/dd36d42db/79962ff34 awaiting reset after origin/main fold; Cobalt a0-autoradio0 (HANDOFF.md; kobo-choir app on choir-handoff-2026-12-20 7b4bba79b from 21f886352)'
  deploy_identity: 'go-choir origin/main 67ce8fae5 with Main CI 50603278341 deploying S0 to staging; Kobo N365 USB-mounted at /Volumes/KOBOeReader: kobod 6b09da7a0f53b975b290fc28ba49df77bc96bf419e1ab09efd62146e6d7871b8 (device-write), kobo-choir 278de1ed7b70f95a546d953df87ff9600cdb7f3c1c108bb1eb4db0762e6c0223, device start.sh and menu label Choir present kobo-choir; KOReader v2026.07.1 installed without a0 plugin/autostart patch; kobo-a0 95a676bb... remains as discarded fallback only; stock reader unchanged.'
  candidate:
    id: K17-C1
    state: rehearsing
    ref: 'go-choir fix/autoradio-freshness-2026-12-20 (d77416812 plus docs) / Cobalt kobo-choir at choir-handoff-2026-12-20 7b4bba79b'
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
      - 'examples/choir/'
  conjecture:
    id: K17-C1
    calibration_claim: none yet (precommit before the first deployed behaviour proof)
    claim: 'A thin Kobo client that opens directly into a real current Autopaper physical newspaper and plays server-generated Autoradio audio stays useful on N365 without local AI; fixing phone ranking to the live prominence/recency rule with dated candidates and freshness rules stops old stories being played as new; podcast time matching uses the existing deterministic 8-band fingerprint locator (no neural voice model) and ads are tolerated rather than skipped.'
    test: 'Read real current Autopaper on N365 through the direct kobo-choir launch with clean exit and stock reader intact; iPhone/bun ranking and prompt tests plus a deployed staging programme request showing fresh-first dated candidates; then Kobo device playback of server speech and measured clip-relocation budget with the deterministic fingerprint locator.'
    edge: missing_oracle
    delta_o: 'Inspect real Autopaper content on device through the new direct launch, then inspect real staging programme requests and listener-visible output for dated candidates, and measure Kobo server-audio latency and clip relocation CPU/bytes on the N365.'
    scope_if_supported: 'Real-content Autopaper physical-newspaper Kobo surface, fresh-aware Autoradio ranking/prompting and server-side thin Kobo playback contract.'
    status: testing
    evidence_refs:
      - 'N365 journal shows kobo-choir drew real content screens in Dec 20 sessions (227/102/77 screens) before the direct-launch edit'
      - 'local bun tests 105 pass for paper/radio-writer/listening/front-fill/never-waits/resume'
      - 'focused go tests internal/agentcore and internal/appdesk pass'
      - 'Cobalt kobo-read 190, kobo-ui 523, kobo-protocol 182, kobod 298, kobo-choir 5 pass'
  decision:
    what: 'Keep Kobo as thin as possible and server-side for AI/TTS/Autoradio; make Autopaper-first real content the product surface now (P0), discard placeholder shells, tolerate ads, and reuse the existing deterministic fingerprint locator for podcast time matching instead of a neural voice model.'
    kind: architecture
    status: settled
    evidence_ref: docs/definitions/choir-kobo-thin-client-and-autoradio-2026-12-20.md
    owner_ratification_ref: owner direction 2026-12-20 (thin client; overnight Autopaper-first; ads not skipped); peer technical sync 2026-12-20 (deterministic fingerprint locator replaces neural voice model for podcast time matching)
  belief:
    believed_state: 'N365 now launches real kobo-choir directly from Cobalt start.sh/NickelMenu: Autopaper and Choir computer files over HTTPS are the working physical-newspaper base. The KOReader a0 plugin/autostart and Cobalt a0 shell are discarded; the old launcher remains in start-cobalt.sh as rollback. Old-story occlusion is fixed in d77416812, reviewed and landed on origin/main at 67ce8fae5 (staging deploy in progress). No server thin-client Autoradio programme/queue/speech API or device audio playback exists yet; podcast time matching reuses the existing deterministic 8-band fingerprint locator (internal/podcastfp / ClipLocator.swift) with no neural voice model needed.'
    main_uncertainty: 'Whether direct-launch kobo-choir behaves cleanly on N365 (content fetch, Back/exit, stock reader return) and how much a physical-newspaper morning flow can be improved overnight without adding device weight; how to wire the deterministic fingerprint locator into the single client-originated fetch within the 4 MiB Task::Fetch cap; staging proof of S0 on a real programme request.'
    next_observation: 'Open Choir on N365 and verify Autopaper front, section, story, source, refresh and exit through the new direct launch; confirm S0 staging deploy; then prioritize P0 polish and coordinate the shared S2 /api/autoradio/ wire shape with the main orchestrator.'
  blocker_or_risk: 'Need device check after the USB start.sh edit (direct kobo-choir launch, Back exit, stock reader return); S0 landed but needs real staging programme request proof; WM6 prominence has no producer writing front scores yet so live ranking uses recency fallback; Kobo clip relocation needs a streaming fetch primitive and measured CPU budget using the existing fingerprint locator; ads must not be skipped and no local model is allowed.'
  next_action: 'Run P0 first: verify the direct Choir/Autopaper launch on N365 with real current content and clear exit, then improve the physical-newspaper morning flow while keeping the client thin. Coordinate the shared S2 /api/autoradio/ programme/queue/speech wire shape with the main orchestrator; wire V0 deterministic podcast fingerprint locator only after S3/S4.'
receipts: []
---

# K17 — Kobo thin client and two-way Autoradio

Standing: governing | kind: wanted | settled-by: owner direction 2026-12-20

Build the Kobo into a thin client for Choir/Autoradio while keeping consequential
AI, speech synthesis, Autoradio selection/DJ/learning and shared ontology state in
go-choir. The iPhone old-story defect is the first slice: Autoradio must lead with
fresh news and show the age of every candidate instead of letting old, heavily
sourced stories occlude newer developments.

## Overnight mission (2026-12-20)

Make the actual N365 as useful as possible with the Choir platform tonight. The
anchor is Autopaper as a **physical newspaper**: the owner wakes up and reads it
first instead of surveillance media. Cherish this device as it is today; scale
e-ink hardware later.

- **Start from the proven spike:** Cobalt `kobo-choir` already reads real Autopaper
  and Choir computer files over HTTPS on N365. The device now launches it directly
  from Cobalt start.sh/NickelMenu (menu label `Choir`). Do not revive the discarded
  presentation-only a0 shell or KOReader a0 plugin.
- **Thin by default:** server owns AI, synthesis, Autoradio selection/desk/learning
  and shared Exact state; the device fetches, renders and plays. The thinner the
  client, the better.
- **Podcast time matching is deterministic:** reuse the production 8-band spectral
  fingerprint locator (`internal/podcastfp`, `ClipLocator.swift`, fixture
  `podcast-clip-fingerprint-v1.json`; 80 bytes/sec, zero ML weights, <10 MB
  streaming RAM, ~150 ms on ARMv7) for exact head/tail clip bounds in the single
  client-originated fetch. No neural voice model is needed on the 512 MB Kobo; the
  locator does not detect or skip ads.
- **Do not skip ads:** an ad or two is fine. Prefer more and better content with
  ads over less/worse content or spending device/server resources detecting or
  removing ads. No ad-skip feature.
- **Overnight order:** P0 real Autopaper physical-newspaper flow on N365 -> S2
  server programme/queue/speech API (shared seam for K18-K20) -> S3 device playback
  on the thin client -> S4 clip relocation -> V0 deterministic fingerprint locator
  wiring -> T0 Texture unification and S5 two-way radio. S0 freshness is already
  landed on origin/main at 67ce8fae5 and needs staging proof only.
- **Never break the stock Kobo reader.** `start-cobalt.sh` and reboot remain
  rollbacks.

## Thin-client boundary

- Kobo fetches and plays server-generated programme/queue/speech audio; no chat app
  and no local TinyVoca/TTS/AI or neural voice model. Podcast time matching uses the
  production deterministic fingerprint locator (V0).
- On-device media work is limited to what DAI attribution requires: one
  listener-IP fetch for podcast clip relocation, deterministic fingerprint
  head/tail time bounds, exact fingerprint cut, tail reuse.
- Ads are tolerated rather than skipped; no ad-skipping feature or resource budget,
  and the locator is not used for ad detection.
- Two-way/multiway radio routes voice prompts into the Autoradio desk on the
  listener's Choir computer; generated speeches go to other agent-users only once
  Autoradio learning is solid.
- The stock Kobo reader stays intact; Cobalt fork changes stay on a handoff branch.
