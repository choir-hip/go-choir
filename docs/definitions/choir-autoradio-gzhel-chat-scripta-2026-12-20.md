---
definition_version: 7
readiness: executable
authority: 'owner architectural principles of 2026-12-20 as recorded in docs/big-picture.md ("Autoradio UX primitives: multi-dimensional content, not a card stack"; "Shared thin-client voice pipeline is an architectural invariant"); product sequence Autoputer -> Autopaper -> Autoradio -> Autocapital, with "getting Autoradio solid" as the proof positive; Android parked until marketing readiness (owner roadmap ruling 2026-12-19).'
review:
  reviewer: none (the owner principles above are the authority for the goal; the design doc is a proposal whose mechanics are not yet ruled; each red station names its own two seats)
  frozen_ref: none
  verdict: none
  evidence_ref: docs/design/autoradio-gzhel-swipe-chat-and-scripta-unification-2026-12-20.md
start:
  captured_at: 2026-12-20T08:10Z
  source:
    canonical_ref: origin/main 7188a7f84
    deploy_identity: 'staging serving 21d76acb1 (podcast clips relocated by fingerprint in the deck) as handed over by the lead on 2026-12-20; Autoradio Build 21 `1.1 (508739)` uploaded to TestFlight. Not independently re-observed in this docs-only lane.'
  what_is_true_now:
    - 'The universal PageDeck card stack still swipes every page uniformly; no `GzhelAxis`, no `AxisPager`, no `axis.contract` exist. The design is `docs/design/autoradio-gzhel-swipe-chat-and-scripta-unification-2026-12-20.md` (status: design, not built).'
    - 'Tapping `bar-mark` still sends Simplex mode `menu` to the native Simplex host, so the menu is a Simplex mode, not a separate layer.'
    - 'The prompt bar is a one-line lens with the hard-coded placeholder "Ask about this page..."; there is no full-screen chat, no file upload in chat, no `/skill-macros`, no dictation-versus-live-voice split and no learned reprompt policy.'
    - 'The on-device model (<2B) answers; the Autoradio cloud desk is reached by the existing fast turn path (`POST /api/autoradio/turns`) and is not looped behind the local model; there is no `/api/chat/*` route and no desk or room addressing.'
    - 'Scripta (`/Users/wiz/Dev/scripta`, another repository) keeps its own chat and Matrix identity backend state; read-only inspection only. The Matrix service VMs `matrix-a` / `matrix-b` are built but not deployed; `packages/pqolm` and `packages/matrix-crypto` are not audited.'
    - 'K13 (Exact 3, `simplex.bin`, local voice) and K14-K16 are working in parallel and edit some of the same Exact contracts (`bar`, `spine`, `app`, `launcher`); K17 (Kobo thin client) is tracked on its own branch.'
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
    - path: /Users/wiz/Dev/scripta
      status: unknown
      class: other_agent_wip
      owner: unknown (separate repository)
      touch: read_only
      recovery: G4 Scripta edits land in their own lane in that repository, never from here
finish:
  deliver: 'Autoradio arranges each surface by its own content logic with a Gzhel-signaled snappy horizontal axis (Radio `Up next <-> Heard`, Paper views, Shows views, Reader neighbours) in place of the uniform card stack; the mark opens a menu without driving the Simplex; the prompt bar unfolds into a full-screen manual and voice chat with file upload, `/skill-macros`, dictation and live voice, and a learned reprompt that may be empty; the on-device <2B model speaks first with the Autoradio cloud desk looping behind it; one chat surface addresses desks and, where a Matrix host exists, human rooms; Scripta becomes a thin client of the same Choir routes.'
  artifact: 'Slice commits on main with their tests and change-log entries: `axis.contract` and the per-surface axis wiring (G1); `chat.contract`, `composer.ts`, `skill-macros.ts`, `reprompt.ts` with `/api/skills` and `/api/autoradio/reprompt*` (G2); `/api/chat/turns|threads|targets` and the shared `voice-pipeline.ts` (G3); `internal/matrixidentity` and the Scripta thin-client lane (G4); the proof scripts `scripts/proofs/autoradio-chat-desk.sh` and the Matrix identity proof; staging and TestFlight receipts.'
  acceptance:
    - action: build the Exact contracts on Exact 2 and Exact 3, run `bun test` in `mobile/AutoradioLab`, and tour a slim simulator (`AR_SIM_NAME`, lead build under the lock) for axis seams, drag, 44 pt tap, reduced motion and an unchanged Simplex; then confirm on staging that the same bundle serves
      proves: G1 retires the uniform card stack for per-surface axes, `bar-mark` opens the menu layer with no Simplex mode impulse, no new `.swift`/`.kt` file exists and the native-boundary ceiling is equal or lower
      evidence_class: CI + Exact/Bun suites + simulator tour + `scripts/check-autoradio-native-boundary`
    - action: on staging signed in, open the full-screen chat, upload a file through the computer's Files, insert and resolve a `/skill-macro`, dictate into the composer without sending, and toggle live voice; read `GET /api/autoradio/learning` after exposure and outcome; then repeat in airplane mode
      proves: G2 delivers the chat surface and the learned reprompt loop (forecast before exposure, outcome settles it), and the literal "Ask about this page..." appears nowhere, online or offline
      evidence_class: deployed proof + Bun/Go suites + test that greps the deleted literal
    - action: run `scripts/proofs/autoradio-chat-desk.sh` on staging (ask the Autoradio desk, request a targeted story edit, ask `@research`) and `scripts/proofs/autoradio-ask-paper.sh`; post the old `/api/autoradio/turns` body against a fixed fake stream
      proves: G3 loops the cloud desk behind the <2B model, addresses desks through precommitment request records, leaves the old route's response byte-identical, and keeps agents out of human rooms
      evidence_class: deployed proof + Go golden-compatibility test
    - action: on `d@e` / drill accounts only, log in two test accounts through the Matrix identity bridge, create a hybrid-encrypted room, federate `matrix-a` to `matrix-b`, and confirm plaintext is absent from both homeserver stores and a stock client cannot decrypt
      proves: G4 gives Scripta's chat surface human rooms over the Choir identity with no duplicated backend chat state
      evidence_class: deployed proof (drill accounts) + `scripts/proofs/matrix-federation.sh` + two review seats and security receipts
  rollback: 'Each slice reverts by git revert of its landing commit. G1 and G2a are UI only. G2b stops reading and writing reprompt records (tape records stay). G3 removes the new `/api/chat/*` routes; `/api/autoradio/turns` is unchanged. G4 deactivates created test accounts; no production data migration without an owner act. This goal-file commit reverts by revert.'
  landing:
    required: true
    environment: staging
    required_receipts: [pushed_commit, ci, deploy, environment_identity, deployed_acceptance]
value:
  better_means: 'A listener moves through Autoradio by the logic of what they are looking at, sees where more content lies without chrome, and talks to the radio, its desks and (later) other people through one surface, while the phone stays Exact and the only native code stays voice.'
  goodharting_would_be: 'Keeping the card stack and painting a Gzhel motif on it; opening the menu by still sending a Simplex impulse; shipping the full-screen chat as a text box with the old placeholder kept as a "fallback"; a reprompt line hard-coded and called learned; a chat target list fixed in the client instead of read from registered desks; adding native Swift to get a gesture or a sheet; claiming Matrix rooms or "post-quantum" encryption on the phone with no crypto host; or a Simulator screenshot standing in for a staging proof.'
homotopy:
  realism_axis: 'surface grammar (G1: axes + menu) -> composer surface (G2a: chat, upload, skills, dictation) -> learned reprompt (G2b: tape-backed forecast and outcome) -> cloud desk loop and desk addressing (G3) -> human rooms and Scripta as a thin client (G4). Each stage keeps the same chat-surface contract; rooms are a target added to it, not a second surface.'
boundaries:
  mutation_class: 'orange for G1 and G2a (UI behaviour and contracts); red for G2b, G3 and G4 (tape and precommitment records, voice orchestration, identity and crypto, cross-repository work); this goal-file commit is green'
  authority_sources:
    - 'docs/big-picture.md, "Architectural principles (owner, 2026-12-20)", principles 4 and 5'
    - 'CLAUDE.md: the phone app is Exact, only voice is native; no switches; no limits on our own model calls; red changes get two seats'
    - 'docs/design/autoradio-gzhel-swipe-chat-and-scripta-unification-2026-12-20.md (proposal; mechanics not yet ruled)'
    - 'docs/definitions/choir-campaign.md owner rulings of 2026-12-19 (Android parked; K13-K16)'
  must_preserve:
    - 'Everything shared code can carry stays in Exact; no new `.swift`/`.kt` outside the voice list; `scripts/check-autoradio-native-boundary` ceiling equal or lower; `Simplex` host, `simplex.bin` and the math-hop physics unchanged (K13 owns their persistence)'
    - 'Every kept surface test id stays except the explicit removed list in design section 3.4; no `pan` on the page host'
    - 'One authority per data kind: desk threads, skills and the reprompt notebook live once on the Choir computer; human room history lives once on the Matrix homeservers; nothing is duplicated into Scripta Postgres'
    - '`POST /api/autoradio/turns` keeps its response (old body byte-identical for a fixed fake stream) and there is one `runAutoradioTurn` implementation'
    - 'No agent or bot is a member of a human room; `@` inside a room is inert; no user-facing "post-quantum" wording before an audit; no token or secret in logs, URLs or the repo'
    - 'No hard-coded reprompt text may return; offline shows the cached accepted line or an empty string'
    - 'No rate limit, cap or spacing on our own model calls; one Mac native build at a time under `~/.cache/autoradio-mac-build.lock`, run by the lead; builders run only the no-native Exact loop; never submit to App Store Review automatically'
  excluded:
    - 'Android work; Simplex persistence, onboarding and signed-out local turns (K13); the Autoradio desk learning and listener-feedback seam (K14); sparse beats (K15); image corpus and Takes distribution (K16); the Kobo thin client (K17)'
    - 'A bundled phone Matrix crypto host (named residual: Rooms on the phone states the web client until funded)'
    - 'Removing Scripta backend code before the Choir routes it will call are deployed'
  protected_surfaces:
    - 'Autoradio native boundary (scripts/check-autoradio-native-boundary, mobile/AutoradioKit/, mobile/exact-package/apple)'
    - 'Autoradio turn path and precommitment / tape records (internal/agentcore/api_autoradio.go, internal/textureowner/prompt_bar.go)'
    - 'Identity and session, Matrix homeservers, account purge (internal/matrixidentity, internal/proxy, internal/platform); guest-security paths need Security-Effect trailers'
    - 'Exact pin and shared build tree'
stations:
  - id: G0
    name: Register K18, its claim and the campaign entry
    scope: This goal file, claim 20261220T0810Z-k18-gzhel-swipe-and-cloud-chat and the campaign section; gates pass.
    class: green
    review: none
    depends_on: []
    carrier: landed on origin/main
    status: landed
  - id: G1
    name: Gzhel axes, per-surface layouts, Simplex decoupled from the menu
    scope: 'Design slice 1: `axis.contract` (`GzhelAxis`, `AxisPager`), Radio `Up next <-> Heard`, Paper views, Shows views, Reader article axis; `bar-mark` opens `layer == "menu"` with no Simplex impulse; retire PageDeck swiping; test ids added and removed per design 3.4; `SimplexTests.swift` updated.'
    class: orange
    review: one seat (non-author)
    depends_on: [G0]
    carrier: 'landed on origin/main 12891f7c2 (Seat 2 Sonnet CLEAR, 2,590 Bun + 45 Swift tests, lane CI 50614127870 9/9 green; uploaded in TestFlight Build 22 1.1 (509046))'
    status: landed
  - id: G2a
    name: Full-screen chat surface, upload, skill macros, dictation and live voice
    scope: 'Design slice 2a: `chat.contract`, `composer.ts`, `skill-macros.ts`, `/api/skills` and `internal/skillmacro`; prompt-bar focus unfolds the surface; upload through computer Files; dictation writes the composer and never sends; live voice is a toggle.'
    class: orange
    review: one seat (non-author)
    depends_on: [G1]
    carrier: 'landed on origin/main 2269af8a8 (Seat 2 Sonnet CLEAR, Security-Effect: none, 2,609 Bun tests, lane CI 50620002522 43/43 green; `/api/skills` live on staging 401; uploaded in TestFlight Build 22 1.1 (509046))'
    status: landed
  - id: G2b
    name: Learned reprompt policy on the tape
    scope: 'Design slice 2b: `reprompt.ts` resolver, `/api/autoradio/reprompt*`, notebook `## How I ask`, precommitment forecast before exposure, outcome settle, lesson pass; delete the hard-coded placeholder everywhere with a test.'
    class: red
    review: two seats (seat 1 DeepSeek v4.1 Flash via OpenCode; seat 2 Claude Sonnet 5.5 via Claude; neither the author)
    depends_on: [G2a]
    carrier: none yet
    status: pending
  - id: G3
    name: Cloud desk loop, shared voice pipeline, multi-agent addressing
    scope: 'Design slice 3: `voice-pipeline.ts` shared turn/clause/barge-in logic, <2B first speech with the cloud desk behind it and one `handoff` event, `/api/chat/turns|threads|targets`, desk targets from registered desks, precommitment request records, `internal/textureowner/prompt_bar.go` exported submit, `autoradio.md` handoff fence.'
    class: red
    review: two seats (as G2b)
    depends_on: [G2a]
    carrier: none yet
    status: pending
  - id: G4
    name: Matrix human rooms and Scripta as a thin Choir client
    scope: 'Design slice 4: `internal/matrixidentity`, `/api/platform/matrix/*`, account-purge extension, room target and `RoomClientPort` in the shared chat surface, Scripta lane in its own repository (named files in design section 6). Prerequisite: `matrix-a`/`matrix-b` deployed with login JWT keys, registration secret and `.well-known`.'
    class: red
    review: two seats plus security receipts for guest-security / identity paths
    depends_on: [G3]
    carrier: none yet
    status: pending
decisions_for_the_owner:
  - id: D1
    question: Axes per surface (Radio two-pane, Paper views, Shows five panes, Reader story neighbours) and no global page swipe?
    why: Sets the surface grammar for G1; reversible by revert.
    options: 'as designed; keep a global swipe on some surfaces; other'
    default: 'as designed (design 7.3 D1); no global page swipe'
  - id: D2
    question: When no learned reprompt line matches, is the placeholder empty?
    why: Decides whether any literal may ever return.
    options: 'empty string; a short neutral literal; other'
    default: 'empty string, never a literal (design 7.3 D2)'
  - id: D3
    question: Fund a bundled hybrid-crypto host for phone Matrix rooms inside G4, or keep Rooms web-first with the phone row stating so?
    why: Decides whether G4 grows a native or WebAssembly crypto seam that the native-boundary rule would have to admit.
    options: 'web-first, phone states the web client; bundle a signed crypto host; other'
    default: 'web-first with the phone row truthful (design 7.3 D3)'
  - id: D4
    question: Are desk target slugs read from registered desks (autoradio, management, research, texture) with no fixed client list?
    why: Keeps the client from owning a desk list.
    options: 'registered desks only; a client allowlist; other'
    default: 'registered desks only (design 7.3 D4)'
owner_rulings:
  - on: 2026-12-20
    decision: product sequence and Autoradio UX principles
    said: 'Product sequence Autoputer -> Autopaper -> Autoradio -> Autocapital; onboarding waits until after the core systems and the pricing/credit logics; getting Autoradio solid is the proof positive; Autoradio UX primitives are multi-dimensional content, not a card stack (as recorded in docs/big-picture.md, "Architectural principles (owner, 2026-12-20)").'
    read_as: 'K18 is the Autoradio UX and chat track of the overnight run beside K19 (Textures are Exact) and K20 (Autocapital). The design doc proposes the mechanics; D1-D4 keep their defaults until the owner rules.'
now:
  status: working
  slice: 'G0, G1 (`12891f7c2`) and G2a (`2269af8a8`) landed on origin/main, live on staging (`051ba0b5b`, `/api/skills` -> 401 unauth), and uploaded in TestFlight Build 22 `1.1 (509046)` (`fe30717c-3854-4f71-951b-36af37bdf1bc`) with zero new native code (30 files / 2,760 lines / 12 names). Next: G2b (red, learned reprompt on tape) and G3 (red, cloud desk loop + shared voice pipeline).'
  source_ref: origin/main 051ba0b5b
  deploy_identity: 'staging serving 051ba0b5bb3a867a607ad0087eb99a476bbe2025 (`/api/skills` -> 401 unauth, Main CI 50622286234); TestFlight Build 22 `1.1 (509046)` uploaded (`fe30717c-3854-4f71-951b-36af37bdf1bc`).'
  candidate:
    id: none
    state: none
    ref: none
    base: none
    digest: none
    scope: []
  conjecture:
    id: K18-C1
    calibration_claim: 20261220T0810Z-k18-gzhel-swipe-and-cloud-chat
    claim: 'Per-surface horizontal axes announced by a Gzhel ornament, with the menu decoupled from the Simplex, can replace the uniform card stack in shared Exact with no native code added and no kept test id lost, and the unfolded chat surface then carries the cloud desk loop without a second turn implementation.'
    test: 'G1 lands on main with green CI, the native-boundary ceiling equal or lower and the removed/added test-id list exactly as designed; the lead''s simulator tour or Build 22 device pass shows Radio swipe between Up next and Heard with the Simplex unchanged.'
    edge: missing_oracle
    delta_o: 'A scripted simulator tour (`mobile/scripts/proof-real.sh`, lead build) that asserts axis seams and the menu layer by test id, so feel is not the only oracle.'
    scope_if_supported: 'The Gzhel axis grammar on Radio, Paper, Shows and Reader in the Exact phone and web app.'
    status: proposed
    evidence_refs: []
  decision:
    what: 'Execute the design in slice order G1 -> G2a -> (G2b, G3) -> G4; D1-D4 default as designed until the owner rules.'
    kind: architecture
    status: proposal
    evidence_ref: docs/design/autoradio-gzhel-swipe-chat-and-scripta-unification-2026-12-20.md
    owner_ratification_ref: 'owner principles of 2026-12-20 ratify the direction (docs/big-picture.md); the mechanics are not yet ruled'
  belief:
    believed_state: 'G1 and G2a are landed on origin/main (`12891f7c2`, `2269af8a8`), live on staging (`051ba0b5b`) and uploaded in TestFlight Build 22 `1.1 (509046)`. Native boundary holds unchanged (30 files / 2,760 lines / 12 names). G2b, G3 and G4 remain pending.'
    main_uncertainty: 'Owner swipe feel check on TestFlight Build 22 (Radio `Up next <-> Heard`, Paper/Shows/Reader axes, menu mark, full-screen chat); K13 Exact 3 cutover coordination.'
    next_observation: 'Owner hands-on feel check on TestFlight Build 22 `1.1 (509046)`, then G2b (red, learned reprompt) and G3 (red, cloud desk loop).'
  blocker_or_risk: 'G2b and G3 are RED and require two non-author review seats; Matrix VMs are not deployed (blocks only G4); Scripta is another repository.'
  next_action: 'Await owner Build 22 feel check while preparing G2b (learned reprompt on tape) and G3 (cloud desk loop + shared voice pipeline), and author the Level 3 onboarding Texture goal file.'
receipts: []
---

# K18 — Autoradio Gzhel surfaces, full-screen chat and Scripta unification

Standing: governing | kind: wanted | settled-by: owner principles of 2026-12-20; the mechanics are settled by G1's staging and device proof

One of the three parallel overnight tracks of 2026-12-20 (K18, K19, K20) in the
sequence Autoputer → Autopaper → Autoradio → Autocapital. K18 is the Autoradio
step: how the app is arranged and how a person talks to it. Read the design
first: [autoradio-gzhel-swipe-chat-and-scripta-unification-2026-12-20](../design/autoradio-gzhel-swipe-chat-and-scripta-unification-2026-12-20.md).
Run with `/goal docs/definitions/choir-autoradio-gzhel-chat-scripta-2026-12-20.md`.

## What runs tonight

G1 then G2a are the stations an overnight run can finish: both are Exact-only
and need no new native code. G2b and G3 are red and wait for two seats each;
G4 waits for the Matrix service VMs to be deployed and for its own
cross-repository lane. A station that cannot run is left `pending`, not faked.

## Seams with the other tracks

- **K13** owns `simplex.bin` and the Exact 3 cutover. G1 only changes what the
  mark sends; coordinate on the shared contracts and rebase, never force.
- **K14** learns from the Listener Feedback Event; the reprompt tape records of
  G2b are a separate record kind and do not change that schema.
- **K17** (Kobo thin client) is tracked on its own branch; its speech endpoint
  is the same shared voice pipeline G3 names, so G3 consumes it rather than
  duplicating it.
- **K19** supplies the Texture revisions that a G3 `handoff` edits; G3 targets
  the existing Texture submit, and moves to the typed blocks only when K19's
  renderer lands.
