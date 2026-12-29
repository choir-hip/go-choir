---
definition_version: 7
readiness: executable
authority: Owner direction 2026-12-27 for a clean feasibility decision followed by current-feature releases. Protected changes still require their own reviews.
review: {reviewer: none, frozen_ref: none, verdict: none, evidence_ref: none}
start:
  captured_at: 2026-12-27T08:42:16Z
  source:
    canonical_ref: origin/main 06e317d800ebd2c62f2a7702b8ab63e652bdabcc
    deploy_identity: scripts/check-live-paper-health OK, staging 821f57778607, Paper 5e0ea3e13691, zero alerts
  what_is_true_now:
    - Exact 2 pin 69f7664971 is the shipping baseline. The installed iOS version recorded is 1.1. No Android production receipt is recorded.
    - Exact 3 f120c7b3c7 headless Rust and Web graph probe passed. The staged preview lost themes and controls. No clean device parity proof.
    - 162 worktrees checked before authoring. 126 clean. Treat every unrelated dirty tree as protected regardless of authorship.
  worktrees:
    - {path: ., status: clean, class: goal_candidate, owner: lead, touch: read_only, recovery: leave in place}
    - {path: "/Users/wiz/.t3/worktrees/go-choir/t3-2c4a33ed-f5bd9d5835ebc5f7", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/.t3/worktrees/go-choir/t3-44ea9e49-caa06448d4b2349c", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/.t3/worktrees/go-choir/t3-6c2119fd-b3889e5542eb72c4", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/.t3/worktrees/go-choir/t3-97d433cf-71051db1d39f3181", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.claude/worktrees/agent-a1b17d86534254466", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.claude/worktrees/agent-a24101c88f35f9b4e", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.claude/worktrees/agent-a2a80fb2d08e619a6", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.claude/worktrees/agent-a4985934c4f3ba589", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.claude/worktrees/agent-a5e1ae4f10af11e01", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.claude/worktrees/agent-aeb30cf812fbca4b3", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.lane/trees/acct-old", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.lane/trees/autoradio-design", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.lane/trees/dl-consent", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.lane/trees/exr-stack", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.lane/trees/lane/tiny-voca-assets", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.lane/trees/lane/tiny-voca-native", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.lane/trees/p1-st2-forecast-fields", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.lane/trees/paper-publish-probe", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.lane/trees/rev-cap5", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.lane/trees/rev-corpus", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.lane/trees/rev-decrec", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.lane/trees/rev-logs6", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.lane/trees/rev-mlist2", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.lane/trees/rev-onboard8", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.lane/trees/rev-open2", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.lane/trees/rev-pk8", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.lane/trees/rev-pro", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.lane/trees/rev-purge", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.lane/trees/rev-purge2", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.lane/trees/rev-resta", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.lane/trees/rev-s3", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.lane/trees/rev-spacer", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.lane/trees/rev-store5", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.lane/trees/rev-texnew2", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.lane/trees/rev-voicemore", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
    - {path: "/Users/wiz/Dev/go-choir/.lane/trees/unified-voice-download", status: dirty, class: other_agent_wip, owner: unknown, touch: forbidden, recovery: leave in place}
finish:
  deliver: Prepare Autoradio iOS 1.2 on pinned Exact 2 for submission first. Once ready to submit, prove clean Exact 3, ship it as the sole Web client on choir.news, polish live and deliver Android on Google Play.
  artifact: Public root build and legacy link receipts, decision record and device matrix, signed release builds, public store listings and verified installed versions.
  acceptance:
    - action: Run M1 controls and record a stock result per OS, any smallest binding and the exact blocker or success. Apply the decision rule below.
      proves: The measured scope of stock support and any required bridge.
      evidence_class: device traces and frozen source review
    - action: For adoption require M2 and M3 on both phones and Web. Record any unresolved gate before deciding.
      proves: The selected client preserves current workflows. Future capability claims extend only to observed experiments.
      evidence_class: matched device recordings, regression fixtures and owner inspection
    - action: Publish clean Exact 3 at https://choir.news/ immediately after M3. Run the M3.5 checks below before M4.
      proves: New and returning visitors reach one client and existing links, sessions and service endpoints survive.
      evidence_class: deployed build hashes, route probes, installed browser journeys and Paper health receipts
    - action: Install signed builds via TestFlight and Play testing, upgrade from the prior supported install where available, then repeat release smoke from both public stores and verify staging API identity and Paper health.
      proves: Existing users can upgrade and new users can install and use both public releases.
      evidence_class: store receipts, installed versions, deployed proof and device logs
  rollback: Retain offline last-good artifacts and routing for incident rollback only. Revert isolated changes before release. Halt phased rollout on regression and issue a corrected higher build for installed users.
  landing:
    required: true
    environment: production
    required_receipts: [pushed_commit, ci, deploy, environment_identity, deployed_acceptance, root_cutover_receipts, store_receipts]
value:
  better_means: Reduce release risk and the cost of changing live software while preserving the experience people already use.
  goodharting_would_be: Calling a custom demo, a green compilation, reduced themes or a store upload a shipped equivalent app.
homotopy:
  realism_axis: Same article and revision bytes from headless evaluator through native controls, ordinary release builds, real workflows and store installs.
boundaries:
  mutation_class: red
  authority_sources: [owner direction 2026-12-27, docs/choir-doctrine.md, AGENTS.md, docs/big-picture.md]
  must_preserve: [one owner per Texture, portable APIs and revisions, shared logic, device privacy, no silent UI degradation, P0 interrupt]
  excluded: [compatibility adapter, team ownership, new shipping features, arbitrary downloaded code, production fork protocol, unapproved spending]
  protected_surfaces: [auth and sessions, publication and tape, owner data, signing, deployment routing, public distribution]
  heresy_delta: None. No renderer gains write authority. Reopen the conjecture before changing that boundary.
stations:
  - {id: M0, name: Capture baseline and edit Autoradio 1 spec, scope: Compare Exact 2 journeys and known defects on matched devices against docs/design/autoradio-1.md, class: yellow, review: none, depends_on: [], carrier: docs/design/autoradio-1.md, status: working}
  - {id: M1, name: Mobile connection, scope: Minimal clean Exact 3 app and upstream controls on iOS and Android, class: orange, review: one seat, depends_on: [], carrier: docs/evidence/exact3-carrier-2026-12-27/README.md, status: working}
  - {id: M2, name: Future capability tests, scope: Minimal isolated article/inbox capability probes on disposable mock fixtures only; record shared/native split, mocks and deviations; findings are engineering lessons in EXACT.md, not a product Texture model or Autoradio 1 design, class: orange, review: one seat, depends_on: [], carrier: docs/evidence/exact3-carrier-2026-12-27/README.md, status: working}
  - {id: M3, name: Parity and decision, scope: Verify desktop windowed mode and every clean client workflow against the M0 baseline and record blockers, class: red, review: one seat, depends_on: [M0, M2], carrier: none, status: pending}
  - {id: M3.5, name: Exact 3 takes over choir.news, scope: Replace Svelte and Exact 2 Web with the clean root build and retire the adapter preview, class: red, review: one seat, depends_on: [M3], carrier: none, status: pending}
  - {id: M4, name: Release polish, scope: Polish current workflows on live choir.news and verify signed mobile upgrades, class: red, review: one seat, depends_on: [M3.5], carrier: none, status: pending}
  - {id: M5, name: iOS 1.2, scope: Pinned Exact 2 with rotating Mesm voices through TestFlight and App Store acceptance and live smoke, class: red, review: one seat, depends_on: [], carrier: docs/ship/release-workflow.md, status: working}
  - {id: M6, name: Android Play, scope: Play test track through public listing and live smoke, class: red, review: one seat, depends_on: [M4], carrier: none, status: pending}
decisions_for_the_owner:
  - id: D1
    question: What if a capability requires owning a substantial engine fork?
    why: Permanent platform maintenance changes release cost.
    options: [retain Exact 2, separately authorize fork]
    default: Preserve the existing service and report the blocker. No automatic switch of scope.
owner_rulings:
  - on: 2026-12-29
    decision: One independent DeepSeek reviewer across K26
    said: 'stop doubling up the deepseek reviewers. one review is fine. the point is to stay focused on the big picture: cutover to exact3 keeping the aesthetic constant'
    read_as: Use one non-author DeepSeek review per change and recheck blockers.
  - on: 2026-12-28
    decision: One independent reviewer for M5
    said: 'dont worry about the 2 reviewer mandate. 1 reviewer is fine for most stuff'
    read_as: One non-author seat suffices for this release. Keep the checks for signing, physical playback, privacy and App Store readback.
  - on: 2026-12-28
    decision: Resume clean Exact 3 at iOS 1.2 submission readiness
    said: 'if its ready to publish you can resume exact 3 now'
    read_as: M5 takes priority until the signed build, release checks and listing are ready for submission. Continue submission, approval tracking and public smoke checks alongside clean Exact 3. The clean preview replaced it on December 28. Publish each verified build to /exact3/. M3 still gates the root change.
  - on: 2026-12-27
    decision: M5 runs independently of Exact 3 and supersedes the earlier iOS sequence
    said: "you have full authority to get ios v1.2 on app store."
    read_as: Release the existing mobile client with Mesm voice cycling and incorporated fixes. When ready assign a separate DeepSeek agent the documented media and submission workflow under lead supervision.
  - on: 2026-12-27
    decision: M3.5 precedes polish
    said: "shipping exact 3 to choir.news should be m3.5. We will polish it while it’s on choir.news. I want to replace svelte and exact 2 versions asap. Burn the boats strategy"
  - on: 2026-12-27
    decision: Sequence
    said: 'I want to prove or disprove that exact 3 works, then polish and ship our current feature set as iOS v1.2 and android on play store. Then add more capabilities.'
  - on: 2026-12-27
    decision: Branches
    said: 'This keeps all textures having a single owner.'
  - on: 2026-12-27
    decision: M2 disposable experiments with M1 acceptance open
    said: 'Proceed with M2 disposable experiments now on this carrier. C42 supports feasibility only. Keep M1 acceptance open and explicitly reconcile pending station/dependency status in the mission.'
    read_as: M1 stays working with its acceptance open; M2 becomes working with no dependency gate for disposable fixture experiments on the sanitized carrier. M3, M3.5, M4, M5 and M6 remain pending.
  - on: 2026-12-27
    decision: Port Carrier scope is a disposable spike only
    said: 'Port Carrier is strictly a disposable spike. It must never become the new Autoradio 1 app or define what a Texture is. My earlier “editable Autoradio/article Texture” means a tiny illustrative fixture only. Do not build an Autoradio clone, custom Texture model, fork protocol or app shell inside Port Carrier. Keep each experiment minimal and isolate its one capability question. Label mocks, shared vs native behavior and deviations from Choir''s existing Texture spec. Stop adding complexity once the question is answered. Carry findings into EXACT.md only as engineering lessons. Actual product design and implementation are separate and must start from Choir''s canonical Texture model and revised Autoradio spec.'
    read_as: M2 remains minimal disposable fixture probes. The Studio mock document, client-string ownership, toy merge and fixture endpoints are labelled as mocks/deviations, never product design. Stop M2 work promptly once its capability question is answered; product Autoradio/Texture design starts separately from canonical Texture doctrine and the revised Autoradio spec.
  - on: 2026-12-27
    decision: Minimal disposable inbox layout probe then stop
    said: 'Run just the minimal disposable inbox layout probe on Web and both phones, separately from Port Carrier. One question: does an incoming layout change preserve unsent draft, focus and playback? Use real playback if feasible, clearly distinguish a counter/mock. Include interruption before network response in draft checks where feasible given the iPhone loss. No additional app shell, persistence protocol, or branch model. Record actual outcomes including failures and report to me, then stop. No production edits.'
    read_as: Separate independent fixture projects asked only that question; draft/focus/playback survived layout v2/v3 and an interrupted delayed request on Web, iPhone and Moto with real tone playback. No product code, persistence, branch model or further fixture expansion; M2 probe work stops after recording the result.
  - on: 2026-12-29
    decision: Replace the earlier clients
    said: "no backwards compatibility with svelte. looking to delete the svelte (and exact 2) once exact 3 works excellently."
    read_as: Retire each client after proving its replacement. Preserve user work and links. No Svelte adapter.
now:
  status: working
  slice: 'Clean client parity work and outstanding mobile acceptance after iOS 1.2 release'
  source_ref: origin/main 1bd034a614
  deploy_identity: staging 2faa2cfcbd79, Paper 382dca68378d, health OK on December 28
  candidate: {id: none, state: none, ref: none, base: none, digest: none, scope: []}
  conjecture:
    id: K26-C42
    calibration_claim: 20261227T1701Z-exact3-moto-carrier-journey
    claim: One shared Exact carrier fetches, edits offline, refreshes to a corrected revision, rejects a truncated frame and restores after restart on both phones.
    test: One build per phone with shared contract and shared compiled X3WD frames over HTTP; compare logs, hierarchy and captures across the six-step journey.
    edge: missing_oracle
    delta_o: iPhone PIDs 15195/15210 and Moto PIDs 21765/22414 followed 360/270 to offline 840, B 630, reject rc -4 kept 630, 720, offline restore 720, then 810; Moto used real swipes/taps, iPhone programmatic shared controls.
    scope_if_supported: Shared contract, local module provider with diagnostic slider-label diffs, local HTTP fixture; no Choir account. iPhone finger touch, fresh container and screen readers open.
    status: supported
    evidence_refs: [docs/evidence/exact3-port-texture.md]
  decision:
    what: Learn through Texture experiments. Preserve workflows and improve layouts. After M3 ship clean Exact 3 as the sole client at choir.news in M3.5. Polish there before Android release. Resume Exact 3 when M5 is ready for submission.
    kind: operational
    status: settled
    evidence_ref: docs/big-picture.md#programmable-textures-and-the-client
    owner_ratification_ref: owner direction 2026-12-27
  belief:
    believed_state: On two separate disposable mock fixtures, shared Exact carried (1) an editable article form with fixture branch/reject/stale/merge/approve/offline checks and (2) an inbox draft/focus/real-tone playback layout change v1→v2→v3 plus interrupted pending request, preserving draft, focus/caret and uninterrupted playback on Web, iPhone and Moto. Neither fixture is a product Texture model, inbox design or Autoradio.
    main_uncertainty: M2 fixture questions directed so far are answered; remaining M2 capabilities (playback-driven visuals with manual override, cancellation/account isolation, lock-screen playback) and the canonical Texture/product design are separate and not proved by these mocks.
    next_observation: Compare the running product journey and its missing capabilities against the matched-device matrix. The disposable Studio and inbox probes are finished. Do not expand them.
  blocker_or_risk: Diagnostic providers and labels depend on unpinned diffs; iPhone finger touch/fresh-container permission, VoiceOver/TalkBack traversal, real Choir backend/auth, canonical Texture model semantics, account isolation/cancellation, lock-screen playback and release packaging remain open. Studio and inbox mocks (flat doc, client/author strings, toy merge, layout JSON, tone playback) are not product design.
  next_action: Keep K26 active through the full Autoradio 1 release inventory. Keep the desktop Paper pixel check from preview f8a653298f. Finish desktop restoration, signed-in Chat and the missing applications in clean Exact 3. Replace Exact 2 handoffs with working destinations. Verify each on Web and both phones where applicable. Publish verified previews and continue to the next open workflow. Verify iOS production installation and playback separately.
receipts: []
---

# K26 — Clean Exact 3 decision and mobile releases

Use the [fixture and acceptance matrix](../evidence/exact3-port-texture.md#release-decision).
Keep the shared domain code, assets and APIs. Build fresh Exact 3 views directly.
No rewriting Exact 2 source, stripping gestures or substituting palettes.

## Exact Texture as a learning interface

December 29 design direction, separate from release proof. A reader should
be able to move from a compact interpretation to its evidence, earlier
program and exact embedded revisions. A conversation is a private Texture.
Each message appends to its history and creates a revision. Its current
interpretation can change without rewriting the transcript.

Address a question to the chosen Texture revision and passage. For an
embedded passage show its parent separately. Preserve the target across
focus changes and reload, recheck access, and distinguish what was known
then from later interpretation. A permitted fork starts independent history
with provenance. Keep the conversation private and require separate authority
to revise the original. Applying another Texture's rendering technique
does not copy its permissions. These principles leave release order intact.

## Front page proof with K27

Use [K27’s two development editions](choir-persistent-newsroom-2026-12-27.md#first-implementation--one-front-texture-across-two-revisions)
as a shared reader check. Keep M2 disposable experiments closed where
settled. In M3 trace the global page through publicFront, paperStories,
listings and openReader. Preserve the existing design as the first source
revision. Record discrepancies now. K27 N8 owns the live edition contract
and the joint deployed proof. Neither mission waits for the other to start.

Compare the ordered revision references actually shown and opened on Web,
iOS and Android. Keep A open as B arrives. Verify that opening A’s lead
still targets A’s story revision, an explicit refresh selects B and
reopening A after restart reproduces A within current access. Test a
withdrawal and a private reorder. No reader action should commission a new
global edition. Preserve the identity of a story independently of audio
queue membership. Keep editorial scores separate from layout assessments.

Preview 050814803b passed the intercepted A/B correction replay in both
Web engines. The actual public page also matched 100 ordered entries and
opened the displayed lead v2 in both. Cold edition replay and native parity
remain open. Keep the [performance baseline](../evidence/k26-ui-perf-2026-12-29.md)
beside the visual control when changing how rows mount.

Use the [App Modules study](../design/exact-3-app-modules-2026-12-29.md)
to distinguish trusted host operations from author code. A checked-in
layout with new data proves projection only. Before claiming programmable
Textures, demonstrate a new interaction reused by a second Texture without
a new provider or release, with access revocation and replay. This research
does not gate parity or authorize loading generated code into the shell.
Before deleting earlier trees prove clean builds independent of AutoradioLab
staging inputs and inventory remaining consumers on each target.

## Replacement work still open

Use the [full release inventory](../design/autoradio-1.md#release-inventory) as the checklist. These immediate gaps do not exhaust it. After each preview, record what works, what remains and the next unchecked workflow in the mission and campaign. Keep M1 and M2 acceptance open until their own evidence exists.

### December 29 release checks

| Area | Evidence and open work |
|---|---|
| Simplex | Live `c7da3de32f` at `/exact3/`. Chromium on desktop Paper returned to the same 1440 × 530 pixels with no exit copy at five seconds when the queue had loaded. The first comparison caught queue insertion. Keep resize, Safari and phone checks open. |
| Windows | Preview `60eda84ab5` passed windowed Settings restore and scrolling under fixed controls in Chromium and WebKit. Both scrolled inactive Paper without changing focus. The owner dropped keyboard adjustment and the Keep control. Desktop Textures retained two readers and one draft in Chromium at `a51057af80`. Finish reload restoration, independent history, selection, scroll, drafts and account boundaries. |
| Shows | Fixtures cover search plumbing, following, queueing, unavailable media and seeking after reload. Verify real publishers, video, feeds, sync and account changes. |
| Account and Settings | Intercepted passkeys, member switching, logout handoff, email registration and recovery-link verification. The root recovery route remains with the existing client. A local Web sample played after narrator selection and left the paused story intact. Verify registration, recovery, switching, real credentials, offline return, onboarding, model settings and live voice previews. |
| Chat | Intercepted checks cover prompt, history, continuation with context, expansion, later typing and lost replies. Selection context is covered by a browser fixture. Finish durable draft recovery, files, macros, dictation, live voice and real replies. |
| Notebook and Textures | Fixtures cover filtering, opening heads and parents, live Markdown editing, per-window autosave, lost-reply reconciliation, conflict review and citation preservation. Verify live. Finish reference navigation, visibility, structured edits and interrupted draft recovery. |
| Files and Imports | Fixtures cover folders, plain text, missing Imports root, upload with no replacement and scoped Texture extraction. Prove real uploads and extraction. Fixtures cover in-app PDF, EPUB chapters, images and Office text. Verify rendering on devices, resume, attachment reuse and recovery. |
| Mail | Fixtures cover Inbox, subject grouping within a page, HTML as text, compose, reply, outbound attachments, drafts and requesting approval. Verify live. Finish inbound downloads, approval review, delivery confirmation and interrupted drafts. |
| Takes | Chromium simulated a microphone, reviewed and discarded one clip, submitted another to an intercepted endpoint and reported a take. Verify device permissions, interruptions, playback, blocking, moderation and real submission. |
| Library and computer | Activity fixtures cover event pages, opening a document and returning from a public story. Browser fixtures cover package confirmation, computer wake and public Choir Desk panels. Verify real permissions, updates and scoped operations. Live telemetry fixtures cover owner and public reads. Finish Health and owner Desk with existing access boundaries. |
| Radio, Paper and public Web | Live Chromium moved queue row two to five, expanded the first Distrobox citation and folded it in place. The packaged Web replay kept the displayed article pin across a correction and a private reorder. It refused substitution and withdrawal. Cold front replay and both mobile hosts remain open. Prove live personalization, full playback, revisions, share, nested returns, public landing, history, bookmarks and script-free HTML. Keep legacy clients until M3 acceptance, then M3.5, live polish and mobile releases. |

- **Simplex and Rothko.** On desktop Paper, open and close with the same mark repeatedly. Verify the rendered tray and its exit copy disappear and the page accepts input. Check actual pixels for sharp rectangles during dismissal and resize. Preserve Exact 2 motion and shared field mathematics.
- **[Desktop windowed mode](../design/autoradio-1.md#phone-web-and-windows).** Open two documents beside a draft. Move, resize, raise, close and restore windows. Verify independent addresses, revisions, history, scroll, selection, caret and focus across narrow and wide layouts. Test account isolation and unsaved work. Keep Simplex reachable after the last close, with no automatic tiling. Closing Radio pauses and minimizes it. Reopening restores queue and position. Other windows leave playback alone.
- **Applications.** Complete Chat, Shows, Textures, Mail, Files, Notebook, Imported documents, Choir Desk and Settings beyond appearance. Prefer [Exact Textures](../design/autoradio-1.md#what-belongs-in-a-texture) where feasible. Exercise the real signed-in workflows, failure recovery and return navigation inside Exact 3. A mock, a tile or a handoff to the legacy client leaves the inventory item open.
- **Release.** Recheck playback, queue, reader and Back alongside these workflows. Publish each verified preview and continue. Only full M3 acceptance unlocks M3.5 replacement of both Web clients, followed by live polish and the remaining mobile work.

## Decision rule

M5 reached public release on December 28. [Build 520275](../changes/2026-12-28-app-store-listing-for-ios-1-2.md) is live in the US, UK and Canada. Physical installation and playback remain open.

The replacement lives in `mobile/Autoradio3`. Start with the [recorded journey](../evidence/exact3-clean-first-journey-2026-12-27.md), [verified cuts](../changes/2026-12-28-exact3-verified-excerpts.md) and [narrated front summaries](../changes/2026-12-28-exact3-public-summaries.md). The Chromium fixtures cover delayed feeds, failed excerpts, listener-selected narration and terminal refill. They establish neither mobile acceptance nor full-article playback. Keep the disposable probes closed. Carry their engineering findings into the product through the canonical Texture model.

Continue M0 and M1 independently. Before rewriting screens, edit the
[Autoradio 1 working spec](../design/autoradio-1.md) against the baseline.
Record intended changes to chat, the player and desktop windows. Compare
workflows against the edited target and retain the original observations.
Prototype M1 and M2 capabilities independently of these design choices.

Serialize Mac builds under the lead lock.
Test both stock hosts before attributing failure to the engine. A demo passing
where stock fails warrants one isolated public bridge experiment. A small
reusable mount is acceptable if shared logic stays shared. Distinguish a
missing device from a negative result. On a confirmed blocker or inconclusive stock
claim at its deadline, report the evidence and smallest viable remedy. Keep
the service intact. A failed experiment cannot satisfy M3 or M3.5. A change
of release target requires a new owner ruling.

M2 covers author edits without rebuilding, single-owner forks and explicit
upstream approval, a rejected update, playback-driven visuals, manual focus,
and inbox edits with a surviving draft. Test account changes, cancellation,
lock-screen playback and offline recovery. M3 requires the full linked matrix,
including every theme, accessibility and owner review on matched hardware.
Preserve workflows, visual quality and accessibility. Record intentional
differences and verify that useful actions remain reachable. Omit the
duplicate public-paper panel above the player. Test one Playing Next queue.
Improve desktop focus, resizing and restoration. Carry the lessons of each
probe into [EXACT.md](../reference/EXACT.md#exact-3-experiments-for-autoradio-1).
Start with an editable Autoradio Texture and measure save to visible change.
Reuse the model for Autopaper, Notebook and Mail. Give any special case a
reintegration test. Defer finishing touches
to M4. As soon as M3 passes, ship without waiting for store builds or M4.

## M3.5 — One public Web client

Prepare the route inventory and checks during M3. Land the routing change
separately with one independent DeepSeek review (owner, December 29). Serve the clean build directly at
`https://choir.news/`. Retire Svelte, Exact 2 Web and the adapter preview
from public serving and routine deployment. No version chooser, split traffic
or parallel public fallback. Preserve shared libraries and server-rendered
publication responses. Audit consumers before deleting obsolete build paths.

- Map existing root, `/exact/` and `/exact3/` bookmarks into the new client.
  Exercise nested routes, queries, fragments, reload and back navigation.
  Preserve publication URLs, embeds, API, auth callbacks, media, link
  association files and the desktop wrapper. Check content types and CSP.
- Verify the deployed revision and assets from clean and previously cached
  Safari and Chromium clients. Exercise service-worker upgrades, existing
  sessions, private drafts, sign-out, playback, themes and cited deep links.
  Prove old caches cannot revive either retired shell. Never clear user data
  to make the upgrade pass.
- Record CI, deploy, build identity and live journeys. Apply the Paper gate
  after deployment and again at minute seven if the guest changed. Restore
  the last known good deployment for a critical regression and reopen M3.5.
  M4 uses the live root as its polish surface.

## Delivery discipline

Record a forecast before each decisive test. Preserve failures and artifact
hashes. Split red surfaces into separately reviewed, deployed changes with
their own rollback and receipts. Follow AGENTS.md for lanes, scripts/land,
Mac locks, native exceptions and live Paper checks. Only disposable d@e
fixtures for adversarial tests. Recheck store requirements before submission.
Owner-only credentials, agreements, spending and irreversible actions await
the owner. Record a blocked store independently and continue the other.
