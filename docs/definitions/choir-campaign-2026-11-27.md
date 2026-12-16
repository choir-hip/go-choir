---
definition_version: 7
readiness: executable
authority: 'the owner, 2026-11-27: "get our big picture into a campaign file, with the campaign tracking missions, many of which are required to reach app release milestones. the first mission is the docs transform"; "from this point forward, i dont see the campaign ever stopping. i may switch orchestrator or interface agents but the campaign will continue. theres always something one can do safely. you just have to calibrate your risk tolerance to the specific conditions you operate under".'
review:
  reviewer: none (the owner's statement is the authority; each station file carries its own)
  frozen_ref: none
  verdict: none
  evidence_ref: none
metamission:
  stations:
  - id: K1
    path: docs/definitions/choir-docs-transform-2026-11-27.md
    readiness: executable
    status: working
    depends_on: []
    note: 'the docs transform and the landing process: this campaign and the plan landed, landings timed and batched, one file per change-log and ledger entry, a document filter that fits the readers that exist. The prerequisite of version 1.1. First on the owner''s word, 2026-11-27.'
  # The standing metamission's other eight missions were audited on 2026-12-01 and closed out of this list (docs/evidence/old-missions-audit-2026-12-01.md; docs/changes/2026-12-01-eight-older-missions-closed-out-of-the-campaign.md). Their unfinished work is in the table below.
  - id: M4
    path: docs/definitions/choir-autoradio-on-android-2026-11-22.md
    readiness: executable
    status: working
    depends_on: []
    note: 'Android: Autoradio 1 with parity on the Motorola from the shared Exact code. Audited 2026-12-01: the signed-out floor (A0) and background play (A2) are proved on the phone; the passkey boundary (A1) landed and waits on the owner''s biometric act; the shell (A3), the model matrix (A5) and hands-free voice (A6) are partly landed; mail secrecy (A4, which now owes a Kotlin copy of the mail seal) and the parity proof (A7) are not built. It follows each step of the app work on its own track.'
  - id: K3
    path: docs/definitions/choir-finish-the-move-to-exact-2026-11-27.md
    readiness: executable
    status: working
    depends_on: []
    note: 'finishing the move of the phone app to Exact on a current Exact, and a turn that completes signed out on the phone. A prerequisite of version 1.1. At the floor it can reach without the owner on 2026-11-28: the signed-in proof passes whole; its decisions D2, D3, D4, D6 and D7 and the device checks wait. It asks the owner (its D1) whether it takes over the phone stations of M1.'
  - id: K4
    path: docs/definitions/choir-infrastructure-after-exact-2026-11-28.md
    readiness: drafted
    status: working
    depends_on: []
    note: 'Node A as a Choir host, a service kind of VM, and the builder, the lander and Mike as its tenants. The owner, 2026-11-28, put it after the move to Exact and before Autoradio''s fixes and features. Worked now on the owner''s word of 2026-12-01 ("we can do the infrastructure work now while other stuff is blocking on decisions"). Both hosts read (I0); the backup proved to restore as far as both databases loading (I1); the service kind designed and waiting on its four questions (I4).'
  - id: K5
    path: docs/definitions/choir-multi-host-2026-12-06.md
    readiness: drafted
    status: superseded
    depends_on: []
    note: 'multi-host: either machine can be lost, by a standby of home on Node A and a switch of home. Superseded on 2026-12-08: the owner asked "is the home concept itself the problem?" and directed that home be "gotten rid of entirely or really minimized". Proved and kept: the warm move, the paper''s move, the home site as a row, home''s services as a module. Its successor is K6; its unbuilt stations each name the K6 station that takes them.'
  - id: K6
    path: docs/definitions/choir-durable-hosts-2026-12-08.md
    readiness: drafted
    status: working
    depends_on: []
    note: 'durable hosts: either server can be lost and no one''s data is lost beyond a stated window of seconds. Two servers alike, a small witness, object storage as the third copy, an established SQLite replicator, a signed epoch and a person''s promotion; the shipping code removed. The owner, 2026-12-08: "between those three servers, we should be able to be resilient to downtime and, durable with respect to user data"; "maybe we dont need a full third server, but a micro aws box for routing plus s3 for cold storage???". Three reviewed lanes are landing. It takes over the rows "1.2 backups in a third place" and "1.6" of the table below.'
  - id: K7
    path: docs/definitions/choir-autopaper-at-scale-2026-12-08.md
    readiness: drafted
    status: working
    depends_on: []
    note: 'the newsroom: the paper''s own writes cut down first (run memory, source references and retention, three prerequisite lanes started 2026-12-08), then several paper computers as clients of the graph, the paper''s computer as a desktop through a linked account, and tokens and sources last. Was "Autopaper at scale". The owner, 2026-12-08: "scaling should be done with multiple vms and the right protocol for desk-to-desk comms across vms"; "the prerequisites are important". Its second paper waits for its prerequisites N1 to N3, the paper''s linked account (N6), K8''s event identity (G1) and K6''s alarms (A2); its free-model station is closed by the vendor''s stated terms (no live call was made), and the devin lane has been refusing since 2026-12-08 05:26Z.'
  - id: K8
    path: docs/definitions/choir-learning-trust-2026-12-08.md
    readiness: drafted
    status: superseded
    depends_on: []
    note: 'the Autopaper object graph (2026-12-08 draft): superseded on 2026-12-16 by K9 (choir-world-machine-learning-engine-2026-12-16.md) after the owner ratified the unified hypergraph world-machine learning engine (origin/main 691933046). Kept from K8: G7 (rectified in docs/learning-engine.md), G10 slices 1-2 (internal/messagekinds and self-settlement guard), and G2a/G1 step 1b (7a04185c2).'
  - id: K9
    path: docs/definitions/choir-world-machine-learning-engine-2026-12-16.md
    readiness: executable
    status: working
    depends_on: []
    note: 'ACTIVE MISSION (owner, 2026-12-16): the unified four-stroke world-machine learning engine (WM0-WM8) across one shared hypergraph primitive, bundled REPL strokes, Choir lane-CI + Methods live feedback, capture local-region compression, hierarchical Autopaper newsroom with multi-horizon prominence and Choir self-citation, and personal privacy / anonymous aggregate seam. Supersedes K8 and the 4 parked Dec 9 SPINE.v3 lanes. Autoradio fixes stay parked until K9 runs autonomously.'
start:
  captured_at: 2026-11-27T08:56Z
  source:
    canonical_ref: origin/main 0a213add2
    deploy_identity: staging on 323df6f3b
  what_is_true_now:
  - Autoradio 1 is on the App Store (approved 2026-11-25) and has no users yet.
  - 'Correction, 2026-12-01: docs/big-picture.md is the plan on the owner''s word, replacing the roadmap, ACTIVE.md and the mission graph; the owner will revise it. Its version table is an order of emphasis and a map of what needs what, not a calendar.'
  - Nine missions are live under the standing metamission of 2026-11-22. About sixty lanes are open in the primary checkout; none belongs to this file.
  - 'Measured on 2026-11-27: a landing takes 12.9 minutes at the median from push to staging serving it, the wait between queued lanes is a convention the deploy does not need, and the time before the push is recorded nowhere.'
  worktrees:
  - path: .lane/trees/big-picture
    status: clean
    class: goal_candidate
    owner: the lead of this session
    touch: goal_owned
    recovery: lane rm big-picture after it lands
  - path: every other lane under .lane/trees
    status: unknown
    class: other_agent_wip
    owner: other agents and the lead of other sessions
    touch: forbidden
    recovery: leave in place
finish:
  deliver: The campaign does not finish. It is the standing list of missions, and it is in good order when every mission in it is working, observing, complete or superseded with named evidence, and the next mission's goal file is written before the current one closes.
  artifact: this file's station list and each station's own goal file
  acceptance:
  - action: read each station file's now.status
    proves: no mission is listed here that nobody is working, and none is called complete without its own evidence
    evidence_class: goal file state
  - action: read docs/big-picture.md beside this file's station list
    proves: every version's needs in the plan are either a station here or named in the table below as not yet a mission
    evidence_class: human inspection
  rollback: revert the commit of 2026-12-01 that folded the standing metamission in; that file is kept, marked superseded, and becomes runnable again
  landing:
    required: false
    environment: not_applicable
    required_receipts: []
value:
  better_means: the share of the campaign's work that runs without the owner's prompting goes up, and the owner's time goes to questions only the owner can answer, approvals of irreversible acts, and sessions of design
  goodharting_would_be: a long station list nobody is working; missions marked working to look busy; questions put to the owner that had a safe default; this file growing station detail; a version counted as shipped that the App Store has not accepted
homotopy:
  realism_axis: each mission is one station entry and its own file
boundaries:
  mutation_class: green for this file; each mission states its own
  authority_sources:
  - the owner's words in docs/inbox.md, which is where this session's statements are kept verbatim
  - CLAUDE.md
  - each station file's authority
  must_preserve:
  - every must_preserve of each station file
  - one Mac native build at a time through the lock
  - 'anything irreversible waits for the owner: a destructive act in production, deleting a person''s data, restricting who may push to main, spending money'
  excluded:
  - 'station detail: a station''s now card is its own authority'
  - a calendar. The versions are an order of emphasis (owner, 2026-11-27).
  protected_surfaces: []
decisions_for_the_owner:
- id: D2
  question: Is the version table's reading of what each version needs correct, in particular that a price and a way to pay, the platform's secrets vault and backups in a third place are needed before 1.2?
  why: It decides which platform missions are authored next and how early.
  options: as drafted; move the vault and backups later; other
  default: as drafted, since being early on these costs less than being late
owner_rulings:
- on: 2026-12-16
  decision: active mission K9 (world-machine learning engine) and focus
  said: '"this should be a throughline mission, and the active mission in the campaign" and "stick to the learning engine for now. its the real core, the part that needs to be derisked. the autoradio stuff is straightforward enough"'
  read_as: 'K9 (docs/definitions/choir-world-machine-learning-engine-2026-12-16.md) is the active mission in the campaign, superseding K8. Build the unified hypergraph four-stroke engine aggressively in ordered, verified phases (WM0 -> WM1-WM3 -> WM4-WM6 -> WM7-WM8) so live feedback guides course correction. Keep Autoradio fixes parked until the learning engine runs autonomously.'
- on: 2026-12-08
  decision: 'order: core before product'
  said: "i realize that we need all these infrastructural and core improvements before we return to product work. well, we got on the app store with the last architecture. now we need to build for scale"
  read_as: 'K6, K7 and K8 come before the return to app and product work (K3''s remaining phone work, the rows for the app made nice, takes, discovery). It replaces, for these three, the order of 2026-12-01 and 2026-12-06 in which the app followed the infrastructure work alone. Not read as stopping M4 or any landing already in flight. Recorded in docs/design/owner-direction-autopaper-scale-and-learning-2026-12-08.md, "Order: core before product".'
- on: 2026-12-08
  decision: the next stage (K6, K7, K8)
  said: "I think the point is that between those three servers, we should be able to be resilient to downtime and, durable with respect to user data."
  read_as: 'with, the same day: "perhaps scaling should be done with multiple vms and the right protocol for desk-to-desk comms across vms. this is how users agents would interact as well" and "every message must be a learning signal". The owner''s words are in docs/design/owner-direction-three-hosts-and-a-minimal-home-2026-12-08.md and docs/design/owner-direction-autopaper-scale-and-learning-2026-12-08.md. The lead authored three stations from them (K6, K7, K8) and marked K5 superseded. The owner did not say "add these to the campaign"; the station files are drafted and each carries its decisions with defaults.'
- on: 2026-12-01
  decision: one plan
  said: "Yes, we should make the big picture replace active.md, the mission graph, and campaign reflect the standing metamission. And we will revise the big picture ofc."
  read_as: 'docs/big-picture.md is the plan and replaces the roadmap of 2026-10-31, docs/ACTIVE.md and the mission graph (this file''s former D1, and D3 of the docs transform); the nine missions of the standing metamission are stations of this file, which is the one /goal runs; the owner revises the big picture.'
- on: 2026-12-01
  decision: order
  said: "I think we can do the infrastructure work now while other stuff is blocking on decisions."
  read_as: K4 is worked now, beside what is left of K3, without waiting for K3 to close. Its own decisions N1 to N8 keep their defaults, and anything irreversible on a host still waits for the owner.
- on: 2026-11-27
  decision: order
  said: "docs transform precedes into sdlc improvements, as that is the next code thing, then exact cutover finishing and android launching."
- on: 2026-11-27
  decision: authority
  said: "we should be aggressive. looking to land as much as possible always."
  read_as: a mission lands what passes its checks and review without waiting for the owner; what is irreversible still waits, on the owner's earlier word in the same session ("approvals for irreversible decisions").
- on: 2026-11-27
  decision: role
  said: "my role becomes answering questions posed by the agents that cant be answered without me, approvals for irreversible decisions, and communicating with the system naturally as part of my expression and co-understanding with it."
now:
  status: working
  slice: 'K9 (ACTIVE MISSION, ratified 2026-12-16): docs/definitions/choir-world-machine-learning-engine-2026-12-16.md, starting at WM0 (Phase 0 formal TLA+ update + SPINE.v3 lane retirement), then WM1-WM3 (unified hypergraph + REPL bundling + live Choir lane-CI/Methods feedback), WM4-WM6 (capture compression + Autopaper newsroom tree + prominence/self-citation), WM7-WM8 (calibration + personal aggregate seam). K8 superseded with its landed foundations kept. Autoradio fixes parked until K9 runs autonomously.'
  source_ref: origin/main 691933046
  deploy_identity: 'staging on 6b4f4b2a986bea6629e269a8963d1c0f91eba0f4 (verified HTTP 200 on 2026-12-16)'
  candidate:
    id: none
    state: none
    ref: none
    base: none
    digest: none
    scope: []
  conjecture:
    id: K-C1
    calibration_claim: 20261216T0746Z-world-machine-phase1-beats-base-rate-on-lane-ci
    claim: see K9 (WM-1, claim 20261216T0746Z-world-machine-phase1-beats-base-rate-on-lane-ci); this campaign file makes no separate claim of its own
    test: K9 station tests and live 7-day lane-CI Brier replay
    edge: independence
    delta_o: one verified phase at a time with deployed receipts before locking the next
    scope_if_supported: none of its own
    status: active
    evidence_refs: []
  decision:
    what: K9 (unified world-machine learning engine) is the active mission; Autoradio stays parked until K9 runs autonomously
    kind: architecture
    status: settled
    evidence_ref: docs/design/world-machine-spec-2026-12-10.md
    owner_ratification_ref: origin/main 691933046 (owner ratification 2026-12-16)
  belief:
    believed_state: 'All Dec 9-10 durable design notes and TLA+ evidence are in the repo, learning-engine.md and world-machine-spec-2026-12-10.md are ratified with zero open contradictions (691933046), staging runs 6b4f4b2a9 cleanly, and K9 is authored as executable with K8 superseded.'
    main_uncertainty: 'Whether updated FourStroke.tla checks supersession exhaustively within tractable bounds, and whether Phase 1 live lane-CI forecasts beat the running base rate by >= 0.02 Brier over 7 days.'
    next_observation: 'TLC verification output on updated FourStroke.tla (K9 WM0) once the owner restarts their computer and starts the run.'
  blocker_or_risk: 'Waiting on owner Mac restart before launching K9 WM0.'
  next_action: 'Run K9 WM0 (update FourStroke.tla for strict per-source L4, grace-buffered L3, and exhaustive supersession; verify with TLC; document retirement of the 4 superseded Dec 9 SPINE.v3 lanes).'
receipts: []
---

# The campaign

The campaign is the standing list of missions. It does not end. An
orchestrating agent may change; this file and the station files carry the
state across.

Run it with `/goal docs/definitions/choir-campaign-2026-11-27.md`.

## What is not yet a mission

Each row is a need from the version table in
[big-picture.md](../big-picture.md) with no goal file yet. A row becomes a
station when its file is written. The order is the version that first needs
it.

**Order, owner, 2026-11-28:** "I'm looking to get the infrastructure changes
(eg node a as choir infra; mike and builder/lander as a vm) happening after
exact, before we return into fixes and feature for autoradio". So the two
host rows marked 1.4 below (service VMs and Node A as a host; the builder,
the lander and Mike as their first tenants) are the next mission to author
after the move to Exact, ahead of the 1.1 row "the app made nice". On
2026-12-01 the owner moved it up again: "I think we can do the infrastructure
work now while other stuff is blocking on decisions." That
mission is authored as K4,
[infrastructure after Exact](choir-infrastructure-after-exact-2026-11-28.md). The lead's
reading, not yet confirmed: the version numbers stay as the table of what
each version needs; only the order of work changes. Before Node A changes
role, [big-picture.md](../big-picture.md) names three things: the backup
target moves to a third place, Node A's config moves out of the Mike
repository, and the two workstations that hold account data are decided.

**The stage of 2026-12-08.** The owner's direction of that day
([hosts](../design/owner-direction-three-hosts-and-a-minimal-home-2026-12-08.md),
[Autopaper and learning](../design/owner-direction-autopaper-scale-and-learning-2026-12-08.md))
is authored as three stations: K6 durable hosts, K7 the newsroom (was Autopaper
at scale) and K8 the Autopaper object graph (was learning and trust). Redrawn
on the night of 2026-12-08 after the owner made the corpus graph primary:
prerequisites (K7), then the graph and trust (K8), then tokens and sources (K7,
last). Rows below that they cover are annotated in place and
kept, because each is covered in part. Not covered by any of them and still
rows: intake out of the paper's computers beyond K7's later station, capture
bodies to object storage as the truth, publisher feeds and an
organisation's private scope.

| Needed by | Mission to author | Kind of work |
| --- | --- | --- |
| 1.1 | finish the move to Exact on the latest Exact, with a signed-out turn that completes on the phone | phone |
| 1.1 | the app made nice, deeper on-device models, the onboarding interview | phone |
| after infrastructure | the conversation logic beside the voice in Exact (turn policy, hands-free state, the turn pipeline, model choice, deck rules; the old X9 to X15), as later stations of the Exact mission | phone |
| after infrastructure; in part K8 since 2026-12-08 ([learning and trust](choir-learning-trust-2026-12-08.md) takes the radio desk's trust stroke, the edition and the paper's first scores; delegation as a protocol act and the capture desk are not in it) | the learning system for the paper and the radio: delegation as a protocol act, the capture desk in shadow and then in charge, the root as designed (the old G3 to G6); turn records, the measure and the offline results E4 and E5, which are on an unmerged lane (the old R1 to R3) | server |
| after infrastructure | the voice pipeline's unbuilt parts: model end of turn, echo handling, the quick local decision, the served model list (the old V3 to V6, V10), and a phone proof of the models already on main | phone |
| after infrastructure | testers and a release an agent runs (the old P7, P9) | phone, App Store |
| when the disk next presses | a store budget: the snapshot captured in one pass, restore inside its budget, the deploy floor (the old S3 to S9) | host |
| 1.2 | takes and social: record on a phone, publish from the person's computer, screen, respond, permalinks | phone and server |
| 1.2 | a price and a way to pay | server, phone, App Store |
| now | the platform's secrets vault (owner, 2026-12-01: "The vault is key infra. Choir needs that too anyway. Both vaults.") | host |
| 1.2; a station since 2026-12-08: K6, [durable hosts](choir-durable-hosts-2026-12-08.md), stations B1 to B3 (restic to object storage from both servers, and a restore drill) | backups in a third place | host |
| 1.3 | discovery: search, explore, podcast explore, the first recommender | phone and server |
| now | alerts by mail to the owner when a provider refuses payment, a backup misses a night or a health check fails (owner, 2026-12-01) | host |
| next iPhone build | alerts as push notifications in the app (owner, 2026-12-01) | phone and server |
| 1.3 | monitoring as a desk, with public figures; the two monitoring apps in the Choir desktop rewritten as one, with the status view in it (owner, 2026-12-01: "We have 2 and they both suck") | server |
| 1.3; a station since 2026-12-08: K8, [learning and trust](choir-learning-trust-2026-12-08.md). The owner, 2026-12-08, named what is learned: "do-say scores for entities and sources". The kept model of the world that a settled claim adds to is its later station C1 | Autopaper's lesson and trust strokes: a kept model of the world that a settled claim adds to, and a per-source weight moved by outcomes that decides which sources enter the context (owner, 2026-11-27; start from docs/design/autopaper-learning-materiality-2026-11-04.md) | server |
| 1.3 | the owner's statements routed from docs/inbox.md into the document that governs each subject, and each linked from the campaign row it bears on | docs |
| 1.4 | service VMs; Node A as an independent host | host |
| 1.4 | the transcription and pictures services | host |
| 1.5 | the desktop app with computer use | desktop |
| 1.6; a station since 2026-12-06 (K5, superseded 2026-12-08) and now K6, [durable hosts](choir-durable-hosts-2026-12-08.md); a person's own machine as a host is its later station M1. Brought forward by the owner's ruling of 2026-12-02 ("Yes multihost goes before app work"), so it follows the infrastructure work and precedes the app phase; earlier weighing (2026-12-01: "maybe we should accelerate multi host, both additional server hosts and also Mac workstation host. Since this will enable zero downtime deployments") | the second-host rearchitecture: host record, writer lease, host key, state that moves; a Mac as a host | host |
| 1.7 | metering, one unit of account, credits | server |
| 1.8 | agentic red teaming | all |
| now | the people's credentials vault, ported from Mike to Go as a host service (owner, 2026-12-01, the same words) | host |
| 1.9 | an MCP client in the computer, driving a computer from outside | host and server |
| 1.10; in part K8 since 2026-12-08 (every message between desks passes the four checks, its station G10; the same rule across computers is K7's mailbox, N8). The engine in self-development and in documents is not yet a mission | the learning engine in everything | all |
| 1.11 | recalibration: a sample of what the document filter hides, read against outcomes | docs |

The second-host design starts early, in host-side lanes, because it is the
longest item and sets the date of 1.6.
