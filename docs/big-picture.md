# The big picture

Standing: governing | kind: decided | settled-by: owner 2026-12-01, distilled in docs/operating-contract-rationale.md: 'we should make the big picture replace active.md, the mission graph'; 'we will revise the big picture ofc' | note: the plan; its version table and order are still to be revised by the owner

Date: 2026-11-27; made the plan on 2026-12-01. Status: **the plan.** The
owner, 2026-12-01: "we should make the big picture replace active.md, the
mission graph, and campaign reflect the standing metamission. And we will
revise the big picture ofc." It replaces
[roadmap-2026-10-31.md](archive/roadmap-2026-10-31.md), [ACTIVE.md](archive/ACTIVE.md) and
the mission graph. It was written as a draft from a two-day planning session
(2026-11-26 and 27) and the owner has not yet cut it down, so where a line
here differs from a later owner statement in [operating-contract-rationale.md](operating-contract-rationale.md) (which preserves quotes distilled from retired `docs/inbox.md`), the later
statement wins and this file is corrected. What exists is still
[current-architecture.md](current-architecture.md). The live missions, and
the file `/goal` runs, are in
[the campaign](definitions/choir-campaign.md).

Each fact below says how it is known: **measured** (a command was run),
**read** (from a file, not run) or **not checked**.

## Autocapital guides the whole sequence

Owner direction, 2026-12-29. Autoputer → Autopaper → Autoradio → Autocapital
is the product order. Whenever we decide what to investigate, revise, render
or delegate, ask what improvement we expect, who backs that judgment, what
else we could do and which outcome will teach us. Preserve that history
across model changes. [Autocapital](learning-engine.md#autocapital) starts
with those decisions. K20's credits and source matching are one application.

## The system in four words

- A **computer** is a person's persistent machine: state, agents, history.
- A **host** is a machine that runs computers and services.
- A **service** is shared work that no single computer owns.
- A **client** is any way in.

| Word | Today | Wanted |
| --- | --- | --- |
| Computer | user computers, all on Node B | an organisation computer; a computer on a person's desktop |
| Host | Node B (production). Node A (a Nix builder, an agents VM, a runner VM and the off-host backup target, all declared in the Mike repository) | Node A as a Choir host; a third machine; a person's desktop |
| Service | Autopaper; podcast work; mail; the model gateway | a vault; pictures; transcription on a server; builders and landers as VMs the platform places |
| Client | the web at choir.news (Svelte desktop plus `/exact/` Exact Web, landing Exact embed); Autoradio on iPhone (App Store v1.1, 2026-12-21); Autoradio on Android (Exact 2 first for Play: Motorola arm64 and Galaxy A13 armv7 lab builds, combined AAB lane; Play Console/$25 owner-side); the `choir` command; `choir mcp`; the Mac app in `cmd/desktop` (a window and a one-way follower; it runs no VM, read) | Mike, as a chat client; outside agents (Claude Code, Codex) through the command and MCP |

A chatbot is one client among several (owner, the 2026-11-27 planning
session): good for debugging a computer and for using it as a tool, and not
something to put inside the web desktop or Autoradio. **Revised by the owner
on 2026-12-20:** that placement was superseded. The Autoradio prompt/text
input bar unfolds to full screen as the manual-mode chatbot, and the chat box
generalizes to multi-agent and human chat over Matrix. See
[Architectural principles (owner, 2026-12-20)](#architectural-principles-owner-2026-12-20).

## What is offered

The roadmap's direction of 2026-11-25 already states three offers: free
worldwide, paid consumer, organisation. This session adds where the compute
is, and a fourth row.

| Offer | Compute | Cost to us per person |
| --- | --- | --- |
| Free Autoradio | the person's phone | serving shared text and models |
| A computer in the cloud | our hosts | a VM, so it is paid |
| A computer on their desktop | their machine | replication and coordination |
| An organisation's own paper and agents | their platform or ours | paid |

The paid product, stated generally: a standing agent over a body of
material that keeps reports, analysis and signals up to date. Autopaper is
its public instance. Deep research on a podcast is a second instance.

**A gap in the free offer (read, not run):** today a voice turn needs an
account key (`TurnGate.swift`) and gets its answer from the server
(`POST /api/autoradio/turns`, `POST /api/system1/judgments`). A turn that
completes on the phone alone, for a person with no computer, is not built.
The onboarding interview depends on it. With no account, a free
listener's state (the queue, what was heard, what the interview learned)
lives only on the phone.

**Today differs from this (owner, 2026-11-27):** every free account gets
its own VM, because there are no users yet. The rule above takes effect
when sign-ups approach what the hosts can hold. K21 station O1 (2026-12-21)
builds the rule: a public sign-up is written free (`computer_entitled = 0`)
and the proxy refuses to create its computer; existing accounts keep theirs and
an operator or invite entitles a cloud computer. Built on a lane, not deployed.

## What we arbitrage

| Gap | What others pay | What we pay |
| --- | --- | --- |
| Amortised research | every question researched from scratch, then discarded | once per item; the result joins the corpus and cheapens the next |
| Where compute runs | cloud voice and inference, per minute, per person | nothing; the person's device does it |
| Persistence | a sandbox rebuilt each session | a computer that is already set up and still running |
| Flat-rate subscriptions | per-token prices | the person's own subscription, through a harness acting as a desk |

The fourth depends on each provider's terms and is the fragile one
([the 2026-11-17 suspension](problems/antigravity-login-suspended-2026-11-17.md)).
The first three depend on nobody's permission.

## The test for order

**Does this make a whole class of things cheaper, or one thing possible?**
Class work sets the order. Single things are what people see; they ride on
the class work and are scheduled around it.

## Decided in this session

Each is the owner's, with the words distilled into [operating-contract-rationale.md](operating-contract-rationale.md) (and the retired 2026-11-27 `docs/inbox.md` preserved in git history).

1. The docs transform comes before more code.
2. Then the move from Swift to Exact is completed and dead code deleted. No
   app fixes or features until it is. No user state is migrated.
3. No cloud voice models.
4. Android may write Kotlin that is later moved to Exact; parity first.
5. Review keeps agents from different providers, at least two for
   security-relevant changes.
6. Node A becomes a Choir host soon after the transform. Choir hosts run
   arbitrary VMs, not only computers.
7. Mike stays, as a chat client of a Choir computer.
8. Integrations wait; the rare core parts come first.
9. Publishing a voice take is for paid accounts only. Talking to the
   phone is free for everyone.
10. An account is for the Choir computer. A free listener has no account,
    and everything that runs on the device works signed out.
11. Plan for where the product is in a year, not only next week.
12. The Choir name is not dropped. The App Store strategy is to appear
    niche: an automated news app is approvable; an app that is an operating
    system, a store or an app generator is not.
13. Problem records are kept and improved, not scrapped. The docs to
   consolidate are theory, architecture and planning.

## The plan

### Now

1. **The docs transform**, in this order: the landing process; this plan
   and the inbox, replacing the roadmap, `ACTIVE.md`, the standing
   metamission, the mission graph and the standing questions; the
   architecture docs into one; the theory docs into one; a few small
   failing checks in place of `doccheck`.
2. **Android parity** continues in its own lanes.

### The unit of planning

The unit is the next App Store submission, about one a week. Each
submission is a real feature step, not a bug-fix release (owner,
2026-11-27).

**Autoradio 1, version 1.1:** the app made nice with the features it has,
deeper use of on-device models, and the onboarding voice interview. The
move to Exact finishes first, on the latest Exact. The docs transform is
its prerequisite and counts as part of 1.1.

**Version 1.2:** takes and social.

The owner's sequence (2026-11-27). The roadmap of 2026-10-31 was not
followed exactly; the app launched. The right-hand column is a first
reading of what each version needs before it can ship, for the owner to
correct. Platform work is a second track: each item is tied to the first
version that needs it.

| Version | What a listener gets | Needed first |
| --- | --- | --- |
| 1.1 | the app made nice; deeper on-device models; the onboarding interview | the docs transform; the batched lander; the Exact pin updated and the move finished; the locked-phone test; a turn that completes on the phone, signed out; account deletion deployed |
| 1.2 | takes and social: record, publish, respond; stories branch into responses | a price and a way to pay (Apple's in-app purchase on iPhone); a take published from the person's own computer; screening before others hear a take; permalinks, so a take or story can be shared; the phone's state carried into a new computer; free sign-ups no longer given a VM; the platform's secrets vault; backups in a third place; a count of how many computers Node B holds; a first security pass on the upload path |
| 1.3 | discovery: search over the paper, the explore feed, podcast explore, the first recommender | the recommender on the phone and as the desk in a computer; monitoring good enough to see what people find |
| 1.4 | transcription and pictures | service VMs; Node A as a second, independent host (its config out of the Mike repository first); rights rules for pictures and transcripts; research amortised into the corpus |
| 1.5 | the desktop app, with computer use | the capability model (manifest, three gates, the tape); a second confirmation for sensitive acts; a security pass before a desktop can be controlled |
| 1.6 | a computer replicated to and running on the desktop | the second-host rearchitecture: a host record, a writer lease, a host key, state that moves. Rolling deploys with no downtime come from the same work |
| 1.7 | solid economics | metering; one unit of account; credits; people's own sources as the paid step; the organisation offer |
| 1.8 | agentic red teaming, in full | self-development in good order |
| 1.9 | integrations | the people's credentials vault; an MCP client in the computer; driving a computer from outside; a harness as a desk |
| 1.10 | the four-stroke learning engine in everything | |
| 1.11 | a week like this one: forgetting and deletion | |

The schedule is adaptive (owner, 2026-11-27): everything is worked on at
once, the versions are an order of emphasis and not a calendar, and the
plan is redrawn as it is learned from. A deletion week recurs.

What the table shows:

- **The second-host rearchitecture is the longest item** and ships at 1.6.
  Its design starts by 1.2 or it sets the date of 1.6. Until then Node A
  adds capacity as an independent host, with no movement between hosts.
- **Money arrives at 1.2,** so the things that make the platform
  production rather than staging (the secrets vault, backups in a third
  place) are due then, not at 1.7.
- **Security passes come before each new exposure** (strangers' voices at
  1.2, desktops at 1.5), with the full exercise at 1.8.
- **Android** follows each version on its own track.

### Next, in order

**Order corrected 2026-11-28 and 2026-12-01 (owner).** "I'm looking to get
the infrastructure changes (eg node a as choir infra; mike and builder/lander
as a vm) happening after exact, before we return into fixes and feature for
autoradio" (2026-11-28); "I think we can do the infrastructure work now
while other stuff is blocking on decisions" (2026-12-01). So items 5 and 6
below (Node A as a host; service VMs, with the lander, the builder and Mike
as tenants) are worked now, beside what is left of item 1, and ahead of
items 2 and 3. The version table above still says which version needs what;
it does not set this order. The numbering below is the draft's and is kept
until the owner's revision.

**The order, owner, 2026-12-01:** "I'm thinking after the infra work then
I'll return to the app, bug fixes and onboarding and podcast integration and
improving the learning system for paper and radio and recording/publishing
takes." And on Mike: "The Mike app will become a choir frontend then will
get published on App Store. The ui will be embedded into choir.news and also
pop out into its own full screen web app. But this is probably a month away.
Many priorities between now and it." So: the infrastructure work; then the
app (bug fixes, onboarding, podcast integration, the learning system for the
paper and the radio, recording and publishing takes); Mike as a Choir front
end about a month out.

1. **Finish the move to Exact.** About a day of agent work (owner). Update
   the Exact pin to the latest first. Design the on-phone turn and the
   onboarding flow into the voice turn code as it moves.
2. **Onboarding (version 1.1).** Autoradio introduces itself, interviews the person and
   sets up the models for their device and account while it talks.
3. **Takes: recording and distributing them (version 1.2).** The owner's focus for the
   month, and the paid step: publishing a voice take is for paid accounts
   only, because voice needs moderation and moderation has a cost. The
   server side is deployed and proven on the drill account (2026-11-18,
   read); a recording made by a phone is not proven, and the only
   moderation built is an operator's removal.
4. **Two vaults** (owner, 2026-11-27: "we need two vaults").
   - *The platform's secrets:* provider keys and host credentials, managed
     by the owner alone. Design exists (2026-10-22, not ratified). The owner
     counts the platform as staging, not production, until this is done.
   - *People's credentials,* ported from Mike to Go as a host service. A VM
     asks for its own owner's secrets; approval of a write comes from the
     owner's signed-in session, never from the VM. Token refresh is needed
     for OAuth sign-ins.
5. **Node A as a Choir host.** Before it: the backup target moves to a
   third location, Node A's system config moves out of the Mike repository,
   and the two workstations that hold account data are decided.
6. **Service VMs.** One more kind beside computers and leased leaf VMs:
   long-running, no tape. Builders, landers, transcription, MCP servers.
7. **Driving a computer from outside:** run a command, read and write
   files, snapshot. The command, MCP, Mike and Choir in Choir all need it.
8. **Landing.** One batched lander that runs the existing `scripts/land`
   logic on rented compute, with our own host as the exercised backup.

Items 4 to 8 are host-side Go and can run beside items 1 to 3, which are
the phone app. The shared limit is the owner's review attention.

### Later, unordered

- Pictures: one service, found (openly licensed, credit stored) and made
  (generated stills); text laid over the picture.
- Deep research on podcasts and any item, amortised into the corpus.
- Permalinks for public Autopaper articles (small).
- Search over Autopaper in Autoradio.
- An Autoradio explore feed.
- Podcast explore and recommendations; new episodes across many shows.
- An MCP client inside the computer, so official connectors (Google's
  hosted servers among them) work without a per-vendor integration.
- Import from Google Takeout.
- Any agent harness as a desk, through one adapter.
- A Mike host VM that uses each person's computer as its workstation; later
  the per-person parts of Mike inside the computer.
- A triage of Mike's upstream (362 commits behind as of 2026-10-30,
  measured from stale refs).
- The organisation computer.
- Social: every story, podcast and published piece branches into
  listeners' responses. The half-built op-ed feature is revisited here.
- An agentic recommender: the Autoradio desk in a paid person's computer,
  and a smaller version that runs on the phone alone.
- Moderation of published takes beyond an operator's removal.
- Deeper use of on-device models.
- More clients, on a one-year view: media production, live streaming, and
  hardware (an e-ink tablet running Autoputer with on-device models).
- Monitoring as a desk, replacing the present monitoring app, readable in
  Autoradio. Publish as much usage and performance data as is safe; decide
  what is the owner's and what is public.
- Zero-downtime deploys: two hosts for planned moves, three votes for
  automatic failover.
- The desktop apps return when computer use is the most asked-for feature
  (owner). Computer use needs no VM work. The desktop as a host (VMs,
  large local models) rides on the second-host work.
- Credits for running a computer on one's own desktop, and one unit of
  account for usage limits.
- People adding their own sources to the paper, as the thing they pay for.
- Autoradio as a desktop app.

## The learning engine applied to documents

Owner, 2026-11-27: "we need to apply the learning engine to documents.
literally." The strokes are those of [learning-engine.md](learning-engine.md).
This is a first reading of what each means for a document.

| Stroke | For a document |
| --- | --- |
| Forecast | A plan entry or a design says what it expects before the work, with a probability. |
| Outcome | Something its author cannot write says what happened: a landing, a deployed proof, a count, the owner's verdict. |
| Lesson | The most general thing learned is written down. A lesson is data: it adds, even when what it says is "stop using that". Nothing earlier is erased. |
| Trust | The filter over everything written: what is read first, what is read on demand, what is not read. It is earned by forecasts settling true, not declared. Forgetting is loss of trust, not deletion. |

So documents may accumulate (owner: "it should be fine that we accumulate
docs, if we have the right way to filter them"). The docs are a log, and
trust selects the view of it. The transform's work is the filter, not the
moving of files.

The filter has to fit the readers that exist (owner: "always read set" is
"implying more control over the agent and the harness than we can
safely"). There are three, and none can be made to read a set:

| Reader | What we control |
| --- | --- |
| An outside harness (Claude Code, Codex, `agy`) | one file it loads itself; after that, what its searches return and what a file's name and first lines say. Its context is compacted and its subagents get only a brief. |
| A review seat | the code and the prompt it is handed. |
| A Choir desk | the functions its cells can call. It queries; it does not load. Here the filter can be a function. |

So the filter lives in four places: the one loaded file, kept short; names
and first lines, which are what a search shows; a query that returns
documents by trust, callable from a shell and from a desk's cell; and the
checks at landing, which are where outcomes are recorded.

Trust can be miscalibrated, and then learning stops, because trust governs
what is seen (owner). So the filter is itself checked: on a schedule, a
sample of what it hides is read against outcomes. The deletion week is
that check.

## Where this sat in the roadmap of 2026-10-31

Kept as written on 2026-11-27, when that roadmap still governed.

The session did not contradict the roadmap; it filled in later stages.
Stage 4 (voice and Autoradio) reached the App Store. "More servers,
zero-downtime deploys" is stage 5. The offers are stage 7. "Images in
articles" is in stage 3. What is new is the order: the docs transform and
the move to Exact come first, and onboarding is named as the revenue step.

## The order after the Node A move (owner, 2026-12-06 UTC)

The owner's words, said while the move's last pieces were landing: "I want
to get the infra to a solid state before returning to the app." Then, in
the order given:

1. **Infrastructure to a solid state**: "running services on node a, db
   replication, and how to have more resilient and efficient infra that
   can survive either machine going down."
2. **The podcast transcription service**, first of the app work because
   it is infrastructure: "right now we're actually not playing podcasts
   in auto radio, but I need to get the podcast segments working back."
3. **Autoradio**: faster to load the radio (keeping the state it last
   played, caching, working better offline); "our symbolic learning ...
   at the paper level and the user level"; "a better job of recording and
   distributing takes".
4. **Computer use**, which "goes hand in hand with replicating state onto
   the workstations", driven from the cloud and from the phone.
5. **The automated comms function**: "read and publish to different
   social media platforms", by first-party and third-party APIs, computer
   use, or a mix.
6. **Android** "at the back of the list".

The lead's reading, not the owner's words: item 1 is stations H1, H0, H2
and R1 of [the multi-host design](design/multi-host-2026-12-02.md); the
Mac as a site (A1) belongs with item 4. This order replaces the version
table above where the two disagree.

## Programmable Textures and the client

**Owner direction, December 29.** Build for Exact 3 without Svelte compatibility.
Delete Svelte and Exact 2 as Exact 3 proves excellent across the responsibilities
each carries. Keep the old clients as references during replacement.
See [Exact 3 App Modules](design/exact-3-app-modules-2026-12-29.md) for the
proposed boundary between platform releases and Texture revisions.

**December 29 research.** Read the [execution and learning comparison](design/exact-texture-execution-and-learning-2026-12-29.md)
for how to improve a versioned program through three casts and four strokes,
[capabilities](design/exact-texture-capabilities-2026-12-29.md) for what a
desk or renderer can do, and [Choir verbs and Exact hosting](design/choir-verbs-and-exact-hosting-2026-12-29.md)
for when self-development is needed. These are proposals. The choice of
containment mechanism remains open.

Owner decision, 2026-12-27. This supersedes the December 25 migration order.
Keep Exact 2 as the reference until K26 parity. The adapter preview stays
parked. Clean Exact 3 is the M3.5 Web release target. No migration, replacement framework
or new interpreter is a prerequisite for the learning engine, social publishing
(including voice Textures), or Choir-in-Choir.

**A Texture is a program.** Start with a constant string or Markdown. The same
work can acquire images, recorded speech, video, charts, reactive calculations
and bespoke controls. Eventually a user and an agent should be able to edit
Mail as a Texture while a draft is open. This is the design target. Today the
typed blocks and v4 scene evaluator implement a subset. Keep text authoring
and historical reads viable. Do not require every desk to emit Exact source.

**What must survive a renderer change.** Choir owns stable object and part IDs,
versioned source, evidence, references, shared state and the meaning of actions.
Keep personal view state and temporary gestures distinct from published state.
Expose reads, subscriptions and authorized operations through versioned APIs
usable by other clients and agents. Preserve the basis of a published result
when showing newer live data. The custodian validates writes. A replay must
never resend mail or republish a take. A new renderer should reopen the same
revision without migrating its meaning or inheriting the author's privileges.

**Authorship and reuse** (owner, 2026-12-27). A durable user edit creates or
advances a single-owner fork on that user's computer. Record the upstream
Texture and exact base revision. Upstream changes leave the fork intact.
Submitting a branch proposes a change. Approval by the upstream human or
authorized agent creates a new upstream revision with attribution. Never
infer a merge from matching variable names. The proposed protocol is unbuilt.

**Texture-first surfaces** (owner, 2026-12-27). Design Autoradio, Autopaper,
Notebook and Mail as programs with layout in Exact. Keep the service API
and the durable work independent of the rendering technology. Prove a
change can become visible in the running app while the user keeps working.
An exception needs a reason and a path back to the same Texture model.
Use Exact 2 to identify capabilities and design strengths. Improve awkward
layouts and desktop window behavior. Omit the redundant public-paper panel
above the player while retaining its useful actions. See the
[experiment log and next test](reference/EXACT.md#exact-3-experiments-for-autoradio-1).

**Release order** (owner, 2026-12-27). First evaluate a clean, adapter-free
Exact 3 client against [the mobile and parity tests](evidence/exact3-port-texture.md#release-decision).
Exact 2 stays the shipping baseline until both feasibility and full parity
are demonstrated. Immediately ship clean Exact 3 at choir.news in M3.5,
retiring Svelte and Exact 2 Web. Polish on the live site in M4 before
Android Play. The [iOS 1.2 submission](changes/2026-12-28-app-store-listing-for-ios-1-2.md) went first on Exact 2. Apple released it on December 28. Continue clean Exact 3. Defer new product capabilities until after those releases.

**Prefer live changes.** Judge a tool by what a person can change while using
the computer. Measure latency, memory, energy and frame pacing where users
feel them. Compiler speed alone cannot justify losing interaction or changing
the publishing format. Preserve the shared app and themes across the cutover. Before
depending on an independent fork, audit license and redistribution terms,
preserve recoverable source and toolchains, reproduce patched builds on all
three platforms and assign maintenance for security and OS updates. The pin
and patches exist. A maintained fork and those guarantees do not.

**First experiment, illustrated Autoradio.** Use the playback clock to select
a cue, open the referenced Texture revision and focus its source, picture or
chart. Seek, pause, change speed and replay. Let a reader take control without
the next cue stealing focus. Continue audio if visual assets are unavailable.
A proposed Autoputer desk could direct these views within user grants while
management retains policy and Autoradio owns the programme. Live computational
cinematography can combine local scenes and rendered footage.

**Research separately.** Compare [OpenUI](https://github.com/thesysdev/openui)
for incremental program edits and [Bloodshot](https://github.com/anomalyco/bloodshot)
for authored scenes against the same task in Exact 2. Test a second renderer
and a headless API reader. For a harder test, edit an inbox during composition,
undo the edit and reopen on another device without losing the draft or sending
twice. Reconsider the runtime on a demonstrated capability or maintenance gap.
Review downloaded software separately under [Apple guidelines 2.5.2 and 4.7](https://developer.apple.com/app-store/review/guidelines/).
Calling code content does not settle review. Start with bundled presentation
capabilities and dynamic media. These experiments authorize no new code loader.

## The product sequence to marketing (2026-12-19, revised 2026-12-27)

1. **Design touches** on Exact 2 including continuous persistent GPU
   **Simplex** (`simplex.bin` cross-launch state).
2. **App onboarding and on-device model configuration streamlining.**
3. **Signed-out / no-Choir-computer local voice turns and retrieval.**
4. **Autoradio desk in the Choir computer and K9 listener learning** (clip
   length, listen versus skip).
5. **Recording, publishing and distributing takes unified into the Automated
   Media Team / Metaplatform.**
6. **Autopaper K9 revisit and sparse, dynamically grown hierarchical beats**
   (`AI -> Multi-Agent Systems / Multiplayer AI -> Choir` seeded; autonomous
   GitHub and sandbox code reporting on Choir and OSS tech).
7. **Rights-clean Image Corpus plus on-demand generation** serving Texture,
   Autoradio, Dynamic Island, and Social.
8. **Better email and external data sources.**
9. **Marketing launch** powered by Choir's own Automated Media Team, which is
   also offered as a flagship paid product: "let Choir automate your own media
   team!".

**Metaplatform insight:** listening to news alone does not inspire people to
record takes. Automating multi-platform content publishing (X, Bluesky,
LinkedIn, audiograms, newsletters) turns Choir into a metaplatform and a key
distribution channel.

## Owner direction, 2026-12-25

- **State is a symbolic program with content embedded in it**, not a chat
  prompt whose message list is the product model ("the message list of a single
  agent isnt the user experience model"). Exact's typed state / retained scene
  is a useful client implementation. The client decision above governs portability.
- **Vision and voice density.** Research and texture RLMs now get image input
  (`choir.ViewImage`, image-fit forecasts); story/editorial photos are never
  cropped and may overlap upward; Textures support multiple pictures and
  related stories show theirs. Autoradio targets about **50% podcast/voice
  airtime** with more feeds/transcripts/clips, many voices (the AI DJ rotates
  naturally), every podcast/take processed into discourse Textures, and
  four-stroke forecasts settling which images and podcasts are chosen.
- **Working plan:** [choir-work-plan-2026-12-25.md](design/choir-work-plan-2026-12-25.md).
  **Live mission list:** [the campaign](definitions/choir-campaign.md).

The live campaign tracks this sequence as K13-K16, working in parallel beside
K9, with three decoupling seams: Listener Feedback Event, Story/Segment Image
Attachment, and Take & Distribution Draft API. See
[the campaign](definitions/choir-campaign.md).

**Updated by the owner on 2026-12-20:** the product sequence is **Autoputer →
Autopaper → Autoradio → Autocapital**. Getting Autoradio solid is the proof
positive. (Refined later the same day: model configuration and onboarding come
right after the thin client works, not after the pricing/credit logics; see
section 3 below.) Autocapital is the next major unlock. The full principles are in
[Architectural principles (owner, 2026-12-20)](#architectural-principles-owner-2026-12-20)
below.

## Architectural principles (owner, 2026-12-20)

These are the owner's architectural rulings of 2026-12-20, recorded verbatim
in intent and dated here so they sit beside the earlier plan rather than
rewriting its history. Where an earlier line here or in
[operating-contract-rationale.md](operating-contract-rationale.md) disagrees,
these win.

### 1. Textures ARE Exact

Markdown ("Gruber markdown gray") is done. Textures are not static Markdown
and not chat-shaped verbose explainer widgets ("grade inflation"). **Textures
ARE Exact:** compiled native interactive editorial documents with strong
typographic and design defaults, authored and maintained by Go RLM/Yaegi desks
and beats.

### 2. Desks, beats and sub-beats are all RLMs

Double down on the Go RLM + Yaegi system (`internal/yaegikernel`,
`internal/agentcore/rlm_reduce.go`) and run self-analysis on it. Desks
(custodian RLMs) and beats/sub-beats (scoped editorial RLMs) share one
recursive RLM substrate.

### 3. Product sequence and where onboarding sits

The sequence is **Autoputer → Autopaper → Autoradio → Autocapital**.

- ~~Onboarding waits until after the core systems and the pricing/credit
  logics.~~ **Refined by the owner on 2026-12-20:** model configuration and
  onboarding come **right after the thin client works**; they are not delayed
  indefinitely. Onboarding is the ultimate fallback and the live integration
  test of the Autoradio four-stroke desk and the Chatbox (text and both voice
  modes), plus **programmatic Texture onboarding**: an interactive Exact Texture
  visual survey where people select interests and slide them left or right for
  tactile intensity, the same Gzhel horizontal-swipe primitive as section 5.
  The campaign calls this Level 3 of its abstraction levels
  ([the campaign](definitions/choir-campaign.md)). (This refinement was relayed
  to the orchestrating agent, not recorded verbatim; the owner confirms the
  wording.)
- Getting Autoradio solid is the proof positive.
- **K20, one application of Autocapital**, covers compute credits for users who
  self-serve or contribute their own models or devices for service computing,
  matched by credits to source content providers.

### 4. Shared thin-client voice pipeline is an architectural invariant

Serving the voice model pipeline (TTS, STT and speech) for thin and low-RAM
clients — weak Androids, 512 MB devices such as Kobo, and the web — is a
permanent architectural invariant, and a direct on-ramp for Autocapital
compute credits. This is our own pipeline serving thin clients, not the
third-party cloud voice models refused on 2026-11-27.

### 5. Autoradio UX primitives: multi-dimensional content, not a card stack

- **Retire the uniform card-stack / Tinder-swiping metaphor.** Every content
  type gets its own sections arranged by its own logic.
- **Gzhel separators** signify horizontal swiping changing semantics: swiping
  left/right on a section shows more content or responds to content. Tab-viewed
  pairs such as Up Next / Heard become snappy horizontal scroll/swipe.
- **Simplex button opens a menu**, preserving the math-hop Simplex aesthetic.
- **Prompt / text input bar unfolds to full screen on focus** as the
  manual-mode **chatbot**: targeted edits, commentary development, file upload,
  `/skill-macros`, menus, and both dictation and live voice as in
  `/Dev/scripta`.
- **Learned reprompt policy:** the prompt bar placeholder (currently
  `"Ask about this page"`) is a learned per-user reprompt policy, and may
  intentionally be empty.
- **Local <2B + Autoradio Cloud Desk → multi-agent and hybrid-encrypted Matrix
  chat:** loop the Autoradio cloud desk behind the <2B on-device model for full
  context; generalize the chat box to address individual desks/agents and human
  users over the hybrid-encrypted Matrix chat protocol already added to the
  repo (`nix/services/matrix-*.nix`), **re-unifying Scripta as a client of
  Choir**. (The Matrix service VMs are built, not deployed; see
  [current-architecture.md](current-architecture.md).)

## Coordinated Dec–Feb Horizon & "Texture All the Things" (owner, 2026-12-21)

Owner direction (2026-12-21) elevating the standing campaign around one unified
primitive and a three-month execution arc:

- **Rest of December 2026 — Platform & Apps Awesome:**
  - Close real-world polish and foundational quality across Autopaper, Autoradio
    1.1, `choir.news`, and Kobo: rights-permitted real image sourcing (Wikimedia
    Commons / public domain ahead of AI generation) + visible article image &
    provenance rendering; native Exact chart pattern Textures (`BlockChart` /
    `BlockScenario`, edge-baked only for non-Exact surfaces); the Yaegi Go ↔
    Exact `TextureRead / TextureCheck / TextureCommit` bridge; and the
    universal Texture-as-agent-context substrate.
- **January 2027 — Dogfood Comms, Marketing & Autonomous Distribution (Choir/Owner First):**
  - Get Choir's and the owner's own comms and marketing automated end-to-end as
    live proof before packaging for others.
  - **Computational Cinematography inside Autoradio (no separate product
    surface; A1 content marketing):** product surfaces stay disciplined
    (Autopaper → Autoradio, with visual streams built natively into Autoradio).
    Starting from the simplest form — segment-paced slideshows of the backing
    stories' images on the Autoradio stage — a connected producer RLM with a
    REPL composes continuous 24/7 interactive video streams over Exact Textures
    (karaoke-synced timed TTS, spliced real photography, animated Exact charts,
    headline rail, safe multi-platform chat steering, and generative
    video/images as constitutive elements rather than the stream itself) once
    dedicated encoder hardware arrives (~1–2 weeks; see
    [design/autoradio-broadcast-stream-research-2026-12-21.md](design/autoradio-broadcast-stream-research-2026-12-21.md)),
    pushed to HLS (`choir.news` logged-out thin client) and RTMP (YouTube Live,
    Twitch, Kick, TikTok Live, then X).
  - **Social Media Beats, Clipping & Participation (Apify + APIs):** start
    under owner/Choir accounts — X "Characters" AI Discourse Beat (tracking what
    key accounts say and omit relative to primary-source world events) and
    TikTok reading/attributed clipping — relieving the human from being forced
    to use social platforms directly to participate.
- **By February 2027 — Turn-Key Org Automated Comms Package & "Texture All the Things":**
  - **Package the January dogfood stack as a turn-key offer for organizations:**
    an org can ingest what it needs, receive continuous text, audio, and visual
    briefs, communicate back into the system, and automate its own comms.
  - **Compounding pattern library:** the tools and Exact Texture patterns
    developed for both **media synthesis (understanding)** and **synthesis
    (creation)** become shared assets whose value scales with usage across
    individuals and organizations.
  - **Future high-value extension (same Exact+voice stream primitive, faster
    loop):** scoping audience to 1-to-few and tightening latency yields a
    **non-human-mimetic live call automaton** (interactive Exact visual/scenario
    canvas + fast voice over WebRTC/Zoom) for sales & solutions engineering —
    explicitly recognized as a hard four-stroke learning problem (delayed/noisy
    outcomes, anti-Goodharting against over-promising, strict capability
    leases).
  - **Full unified product:** automatic newspaper and radio, **fully
    multiway/social Autoradio**, **private hybrid-encrypted human user chat**,
    and **"Texture all the things" (Exact Texture)**:
    - Contrast with "Artifacts" created by chat threads: **a Texture is the
      abstraction of the chat thread.** The prompt bar is the input, and the
      agent's response is a verified UI change to the Exact Texture — plain text
      on screen when that is right, and arbitrarily complex interactive
      execution otherwise.
    - Every persistent RLM (collapsing `desk`, `beat`, `subbeat`) carries
      Texture tools for its own versioned self-Texture (charter/prompt, agenda,
      objectives, predictions, results/verification, measurement, impact
      estimations, and transclusions) under custodian write leases.
- **Canonical 2026-12-21 design & research records:**
  - [design/universal-texture-agent-context-and-exact-bridge-2026-12-21.md](design/universal-texture-agent-context-and-exact-bridge-2026-12-21.md)
  - [design/texture-as-layout-and-visual-surface-2026-12-21.md](design/texture-as-layout-and-visual-surface-2026-12-21.md)
  - [design/autoradio-broadcast-stream-research-2026-12-21.md](design/autoradio-broadcast-stream-research-2026-12-21.md)
  - [design/capture-desk-entity-visuals-and-exact-textures-2026-12-21.md](design/capture-desk-entity-visuals-and-exact-textures-2026-12-21.md)

## 10-Day Finish-Strong Plan, App Versions 1.2–1.5, Free Tier & Onboarding, and App Store Exact Rules (owner, 2026-12-21)

Updated 2026-12-21 immediately after **Autoradio 1 v1.1 (Build `510786`)** entered App Review (`WAITING_FOR_REVIEW`, with automated ASC release CLI and 40 Rothko/Gzhel screenshots + 29.5s App Preview). Goal: finish the final 10 days of 2026 strong at a **~2 App Store releases per week** cadence while server/web tracks deploy continuously:

| Version / Target | Autoradio 1 Client Focus (Pure Exact) | Parallel Server / Web Platform Track |
| --- | --- | --- |
| **1.1** *(Dec 21 — Submitted)* | Rothko Triad/Daylight & Gzhel looks, K19 T4 v2 blocks, scrollable headings + full-screen reading, compact upward chat bar, segment-paced visual stage, Shows/Imports polish. | Live on staging (`9a96d046a`). |
| **1.2** *(Target Dec 23–24)*<br>**Paper, Radio & Living Textures** | Unfolding transclusion (Paper ↔ Texture unified in place); complete Chat modes (text + dictation + hands-free 2-way voice looped to Autoradio cloud desk; learned reprompt placeholder); `BlockFigure` real entity/research photography with provenance; Shows, Email & Connections polish. | Capture Desk cutover (retiring the 2,986 legacy `management_task` queue & 832 ms SQLite `write_pool` stall); wire unwired K9/K15 (`CastNewsroomSurprises`, `DetectAndPromoteEmergentBeats`, Store B `mentions_entity`, prominence writes to `scores.json`); programmatic Wikidata/Wikimedia entity visuals + Research REPL tools; K19 T5 live `choir.texture_doc.v2` producer. |
| **1.3** *(Target Dec 26–27)*<br>**Takes, Magazine & Encrypted Chat (Launch Ready)** | Studio voice takes (record, edit, publish) + **Apple Guideline 1.2 Report/Block/screening**; Magazine (owner essays, interactive case studies, show reviews & transclusions); hybrid-encrypted Matrix chat in unified Chatbox (re-unifying Scripta); content-shaped Rothko Fields (`rothko_field`, 0 px corners, 120 Hz). | Deploy Matrix E2EE service VMs (`nix/services/matrix-*.nix`); score K9 Dec 24 7-day lane-CI Brier clock & K20 top-20 shadow report; `choir.news` Exact WIMP desktop prototype (preserving SSR `/pub/...` permalinks). |
| **1.4** *(Target Dec 29)*<br>**Free Tier & Onboarding (`K21`)** | Dedicated mission ([K21](definitions/choir-free-tier-and-onboarding-2026-12-21.md)): free-tier no-cloud-VM mode; device-aware on-device model selection & download (RAM/storage → Silero, Fluid Speech Pro/Mini, Tiny Voca, `<2B` local LLM); signed-out local voice turns & retrieval; programmatic Exact Texture onboarding survey (Gzhel horizontal intensity swipes) + clean state carry on sign-in. | Auth/vmctl free-tier no-VM admission split (free = local phone; cloud VM = invite/paid; verify Account Deletion purge & S3 restore); `choir.news` Exact WIMP desktop cutover; Universal Agent Self-Texture pilot (`TextureRead/Check/Commit`). |
| **1.5** *(Target Dec 31)*<br>**Visual Radio & Choir-in-Choir** | Visual Radio: Autoradio desk writes Exact visual scenes (native declarative blocks + zero-bridge sandboxed visual-stage WebView for custom desk-authored Exact visuals). | Same Exact Visual Radio scenes feed the 24/7 FFmpeg HLS/RTMP broadcast encoder (for January encoder hardware); **Choir-in-Choir** capstone (engineering RLM running self-development capsules over its Self-Texture with calibrated lane-CI predictions). |

### App Store & Google Play Exact Code Boundary (Verified 2026-12-21)

Against Apple App Store Review Guidelines **2.5.2** and **4.7**, Apple DPLA **§3.3.1(B)**, and Google Play's **Device and Network Abuse** policy:

- **Allowed OTA in `Autoradio 1` (iOS & Android):** (1) Pure declarative Exact Textures (`choir.texture_doc.v2` + declarative charts/scenes/Rothko fields) rendered by compiled native Exact views, and (2) desk-authored **Visual Radio** Exact visuals compiled to Exact's web/SVG/Canvas output and rendered inside a **locked-down, zero-native-bridge `WKWebView`/`WebView` visual stage** (no arbitrary network fetches, no native API expansion, strictly within the app's advertised news/radio/editorial visualization purpose).
- **Never OTA without App Review:** **Novel AppAgents** introducing new app capabilities, native API hooks, or unreviewed mini-app storefronts. Novel AppAgents run freely on **`choir.news` Web** and ship to iOS/Android only through a reviewed App Store release.

## Designs that already cover parts of this

Read these before writing anything new. Finding the first one late is what
showed the size of the docs problem.

- [design/resource-fabric-2026-10-31.md](design/resource-fabric-2026-10-31.md):
  sites, placement, a home per computer, the Mac as a writer, Choir in
  Choir, the native capability model, the organisation. The fabric model
  was accepted by the owner on 2026-10-31. It does not cover service VMs,
  a vault for people's credentials, rolling a platform release, or the
  free offer.
- [archive/provider-vault-and-model-policy-design-2026-10-22.md](archive/provider-vault-and-model-policy-design-2026-10-22.md):
  a vault for the platform's own provider keys (a proposal, not ratified).
  Mike's vault is for people's credentials. They are two vaults (owner,
  2026-11-27).
- `reference/AUTORADIO-TAKES.md` and the takes row of
  `current-architecture.md`: what is built for takes.
- `design/coding-agent-desk-over-mcp-2026-11-09.md`, with
  `internal/claudedelegate` and `cmd/choir-desk-mcp`: a harness as a desk,
  partly built.
- `reports/desktop-sync-and-local-vms-2026-10-14.md`: the desktop design
  (not read in this session).
- In the Mike repository (`~/Dev/mike`): `docs/vault.md` and `infra/vault`
  (about 1,960 lines of TypeScript, no dependencies), `infra/workstation`
  and `infra/node-a`, `computer-helper` and `computer-helper-rs`.

## Measured in this session

- **Size:** about 7,700 tracked files. Go 1,098,000 lines (567,000 product,
  531,000 test). Markdown 1,641 files and 4.4 million words. Swift 35,000
  lines (21,400 source, 13,100 test). 14,449 commits since 2026-04-10,
  3,699 of them in the last 30 days.
- **Docs by folder, in words:** archive 1.21 million, problems 0.71 million
  (490 files; 296 have no status line), design 0.70 million (145 files),
  evidence 0.43 million, definitions 0.38 million.
- **Swift that must stay native,** judged against Exact at its head on
  2026-11-26 (read, not run): about 5,000 to 6,000 lines. About 7,000 to
  8,000 more could be shared code. About 1,300 are dead or development
  only.
- **Exact gaps that keep code native:** no raw audio in or out of shared
  code; no reading a streamed POST response; no device memory or disk
  facts; downloads capped at 1 GiB with no resume.
- **Landing:** `scripts/land` is a hand-built serial queue tied to a VM on
  Node A; about 25 minutes per lane by its own comment. `main` is not
  protected.
- **CI:** of the last 40 runs on `main`, 25 passed (median 12 minutes) and
  15 failed, 10 of those in Vocabulary Gates.
- **`doccheck`:** 1,918 lines; its default mode reports and always exits
  0, so it gates nothing.
- **VM control:** `internal/vmctl` 24,100 lines and `internal/vmmanager`
  15,300, tests excluded; 53 lines in them mention Node B or a single
  host.

## Read by agents on 2026-11-27 (not run; counts approximate)

- **A second host is a rearchitecture of control, not of the VM.** One
  control process holds every VM in memory with one local file behind it; a
  computer has no host recorded; about 20 local state paths, none
  replicated; nothing stops two hosts booting one computer; the deploy is
  one 1,186-line script for one host. The host record, writer lease and
  host key of the fabric design are not in the code.
- **Service VMs are an extension.** A VM kind field exists with one value.
  The obstacle is boot, which requires a computer id, an owner, a
  credential envelope and a route record. They can come first, on Node B.
- **Landing.** Push to staging serving is 12.9 minutes at the median (8.1
  to 24.9, measured over 21 runs): 6.0 for CI and 6.8 for the deploy. The
  wait between queued lanes is a convention; the deploy already lets a
  newer commit supersede a queued one. Time before the push is not
  recorded anywhere; three failed runs show 10 to 22 minutes.
- **Vocabulary Gates** is about fifteen structural lints. Its ten failures
  on 2026-11-26 were one lint failing on an expiry date, not on a change.
- **Designs.** About 18 designs carry an owner ruling and still govern; 12
  are linked from no always-read doc. In `docs/design`,
  `docs/definitions` and the top level: 51 files govern (266,000 words),
  126 are built, 30 superseded, 27 undecided, 47 unsorted. There are three
  vault designs, a dozen storage designs and four SwiftUI-era app designs.

## Not known

- How long a landing spends before its push, step by step.

- What a turn costs the server for an account with no computer.
- Barge-in latency if the turn policy moves to shared code.
- Whether shared code keeps running on a locked phone. Read at Exact
  `8552d20f9` (2026-11-27): Exact does not freeze the page while the app
  holds a playback or speech claim, and nothing in that rule changed since
  our pin. Whether iOS keeps the process running is not measured by us or
  by Exact. A ten-minute locked-phone log settles it; the native deck's
  fallback rules stay until it is run.
- Whether `choir mcp` can run a command in a computer today.
- What memory a Choir VM allows, which decides whether Mike's backend fits
  inside one.
- Whether the tests hold usable end-to-end checks.
- Rights for showing another show's full transcript.
