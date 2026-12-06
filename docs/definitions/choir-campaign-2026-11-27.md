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
    status: working
    depends_on: []
    note: 'multi-host: either machine can be lost. The warm move and the paper; a site that keeps itself clean and follows deploys; the loss of Node A drilled; sessions and mail into PostgreSQL, one address for home, the standby home on Node A with a switchover drill; the deploy as a two-host sequence. The owner, 2026-12-06: "I want to get the infra to a solid state before returning to the app"; "Yes, we should add multihost mission to the campaign". It takes over the row "1.6" of the table below. The first week on Node A (computers moved, restarted, refreshed, the site following deploys) is its start receipt.'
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
  slice: K4 (I1, I3 and I4, which need no purchase and no change of a host's role); K1's T9 done 2026-12-01
  source_ref: origin/main 5844447d4
  deploy_identity: staging on 774e87d2f
  candidate:
    id: none
    state: none
    ref: none
    base: none
    digest: none
    scope: []
  conjecture:
    id: K-C1
    calibration_claim: C257
    claim: see K1 (ledger C257); this file makes no claim of its own
    test: the station files' tests
    edge: independence
    delta_o: one landing at a time with its own proof before the next
    scope_if_supported: none of its own
    status: active
    evidence_refs: []
  decision:
    what: none
    kind: none
    status: none
    evidence_ref: none
    owner_ratification_ref: not_applicable
  belief:
    believed_state: 'one plan since 2026-12-01: the big picture, with this file as the list of missions. K1''s closing pass and shortened loaded file wait on the owner. K3 is at the floor it reaches without the owner. K4 has its facts, a backup shown to restore both databases, and a service kind designed. Eight of the nine older missions were audited and closed on 2026-12-01; Android (M4) stays.'
    main_uncertainty: whether the infrastructure work fits the twenty hours the owner gave it
    next_observation: the first landing verified on GitHub Actions; the owner's revision of docs/big-picture.md
  blocker_or_risk: none
  next_action: 'K4: the stations that need no owner decision, in its own file''s order; K3''s remaining work when its decisions or a phone arrive'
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

| Needed by | Mission to author | Kind of work |
| --- | --- | --- |
| 1.1 | finish the move to Exact on the latest Exact, with a signed-out turn that completes on the phone | phone |
| 1.1 | the app made nice, deeper on-device models, the onboarding interview | phone |
| after infrastructure | the conversation logic beside the voice in Exact (turn policy, hands-free state, the turn pipeline, model choice, deck rules; the old X9 to X15), as later stations of the Exact mission | phone |
| after infrastructure | the learning system for the paper and the radio: delegation as a protocol act, the capture desk in shadow and then in charge, the root as designed (the old G3 to G6); turn records, the measure and the offline results E4 and E5, which are on an unmerged lane (the old R1 to R3) | server |
| after infrastructure | the voice pipeline's unbuilt parts: model end of turn, echo handling, the quick local decision, the served model list (the old V3 to V6, V10), and a phone proof of the models already on main | phone |
| after infrastructure | testers and a release an agent runs (the old P7, P9) | phone, App Store |
| when the disk next presses | a store budget: the snapshot captured in one pass, restore inside its budget, the deploy floor (the old S3 to S9) | host |
| 1.2 | takes and social: record on a phone, publish from the person's computer, screen, respond, permalinks | phone and server |
| 1.2 | a price and a way to pay | server, phone, App Store |
| now | the platform's secrets vault (owner, 2026-12-01: "The vault is key infra. Choir needs that too anyway. Both vaults.") | host |
| 1.2 | backups in a third place | host |
| 1.3 | discovery: search, explore, podcast explore, the first recommender | phone and server |
| now | alerts by mail to the owner when a provider refuses payment, a backup misses a night or a health check fails (owner, 2026-12-01) | host |
| next iPhone build | alerts as push notifications in the app (owner, 2026-12-01) | phone and server |
| 1.3 | monitoring as a desk, with public figures; the two monitoring apps in the Choir desktop rewritten as one, with the status view in it (owner, 2026-12-01: "We have 2 and they both suck") | server |
| 1.3 | Autopaper's lesson and trust strokes: a kept model of the world that a settled claim adds to, and a per-source weight moved by outcomes that decides which sources enter the context (owner, 2026-11-27; start from docs/design/autopaper-learning-materiality-2026-11-04.md) | server |
| 1.3 | the owner's statements routed from docs/inbox.md into the document that governs each subject, and each linked from the campaign row it bears on | docs |
| 1.4 | service VMs; Node A as an independent host | host |
| 1.4 | the transcription and pictures services | host |
| 1.5 | the desktop app with computer use | desktop |
| 1.6, brought forward by the owner's ruling of 2026-12-02 ("Yes multihost goes before app work"), so it follows the infrastructure work and precedes the app phase; earlier weighing (2026-12-01: "maybe we should accelerate multi host, both additional server hosts and also Mac workstation host. Since this will enable zero downtime deployments") | the second-host rearchitecture: host record, writer lease, host key, state that moves; a Mac as a host | host |
| 1.7 | metering, one unit of account, credits | server |
| 1.8 | agentic red teaming | all |
| now | the people's credentials vault, ported from Mike to Go as a host service (owner, 2026-12-01, the same words) | host |
| 1.9 | an MCP client in the computer, driving a computer from outside | host and server |
| 1.10 | the learning engine in everything | all |
| 1.11 | recalibration: a sample of what the document filter hides, read against outcomes | docs |

The second-host design starts early, in host-side lanes, because it is the
longest item and sets the date of 1.6.
