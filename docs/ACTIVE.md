# ACTIVE — Confirmed Work View

Standing: governing | kind: wanted | settled-by: named the live station list in CLAUDE.md Product; the campaign file may replace it (owner decision D3 open)

**Status:** curated transition view. It is narrower than the legacy mission
corpus and does not make an unverified graph status into a live work claim.
Sequencing: the owner's roadmap,
[`roadmap-2026-10-31.md`](roadmap-2026-10-31.md) (data system, Mac app and
sync, the learning engine/self-development/Autopaper, voice and Autoradio, the five S's,
agentic red teaming, economics, launch); this file names the live station in
it. The 2026-10-14 sequencing and the 2026-09-22 R-series stack are
superseded; the mission format is
throughline (`skills/throughline/SKILL.md`). Direction:
[`reports/choir-state-and-vision-2026-10-14.md`](archive/reports/choir-state-and-vision-2026-10-14.md).

## Added 2026-11-27: the campaign

The owner, 2026-11-27: "get our big picture into a campaign file, with the
campaign tracking missions... the first mission is the docs transform."
[The campaign](definitions/choir-campaign-2026-11-27.md) is the standing
list of missions and does not end. Its first station is
[the docs transform](definitions/choir-docs-transform-2026-11-27.md): a
document filter and a batched, timed landing (both proved 2026-11-27; its
closing pass waits on the owner). Its third is
[finishing the move to Exact](definitions/choir-finish-the-move-to-exact-2026-11-27.md),
authored 2026-11-27 and at the floor it can reach without the owner
(2026-11-28). Its fourth, by the owner's order of 2026-11-28, is
[infrastructure after Exact](definitions/choir-infrastructure-after-exact-2026-11-28.md):
Node A as a Choir host and the builder, the lander and Mike as VMs the
platform places, before Autoradio's fixes and features; drafted, nothing
built. Its second station is the
standing metamission below, unchanged, until the owner rules on folding it
in. The plan the campaign follows is [big-picture.md](big-picture.md), a
draft; the owner's words behind it are in [inbox.md](inbox.md).

## Run this: the standing metamission

`/goal docs/definitions/choir-standing-metamission-2026-11-22.md` (owner,
2026-11-22: "make a metamission which covers them both, and any 3rd or nth
mission we add. so we can keep /goal running continuously"). It lists the
live missions below and holds only what they share: the landing order and
the machines.

## Added 2026-11-23: the metamission holds every plan

The owner, 2026-11-23: "i want the metamission to contain all of our plans
going forward... what we stay on with /goal for the next multiple weeks."
Five missions were added as intentions, each with its own file:
[records and measurement](definitions/choir-records-and-measurement-2026-11-23.md) (first),
[the voice pipeline](definitions/choir-voice-pipeline-2026-11-23.md),
[shipping the app](definitions/choir-shipping-the-app-2026-11-23.md),
[operations](definitions/choir-operations-podcasts-and-providers-2026-11-23.md) and
[Autoradio in the desktop](definitions/choir-autoradio-in-the-desktop-2026-11-23.md) (deferred).
Android is live again on the owner's 2026-11-25 word: build Autoradio 1 for the
connected Motorola with feature parity with the shipped Exact iOS app. Storage
runs in the background. The design is being worked through with the owner in conversation
([session record](design/design-session-2026-11-23.md),
[ideal-form draft](design/ideal-form-draft-2026-11-23.md)); experiments come
before the engine's design is decided.

## Live goal: Autoradio 1 on Android, reactivated 2026-11-25

The owner, 2026-11-25: "we have a choir platform... it should stay as is. we
have web. same, stay. ios with exact (research exact). it should stay. just got
to app store. what we need is android... need to get feature parity with exact
ios for exact android... goal is to build autoradio 1 for the connected
android." Goal:
[`definitions/choir-autoradio-on-android-2026-11-22.md`](definitions/choir-autoradio-on-android-2026-11-22.md).
The Motorola (64-bit, 3.4 GiB) is the physical target and low-end model
benchmark. The mission keeps Choir, web and iOS unchanged, implements only the
missing Kotlin native seams in the shared Exact app, and proves the version 1.0
APK on the phone. The Samsung remains out by default.

Station state (2026-11-27): A0 inventory and A3's first web proof are recorded;
A2 landed (`c7b1ed39e`) — the phone plays the station, survives Home and obeys
the media session, proved on the Motorola; A1 landed (`774e87d2f`) — staging
serves the Android association file and accepts the Credential Manager origin,
and the d@e passkey sheet/relaunch/sign-out wait on the owner's biometric act
(no fingerprint or face was enrolled at A0). Next: A4 mail secrecy, then A6's
hands-free voice, then A7's parity matrix; A5's model benchmark is partly
landed with the JNI/ONNX runtime.

## Live goal from 2026-11-22: storage efficiency

The owner, 2026-11-22, after Node B's disk refused deploys and wakes: "the
new storage work should be written up as a new throughline mission added to
the metamission". Goal:
[`definitions/choir-storage-efficiency-2026-11-22.md`](definitions/choir-storage-efficiency-2026-11-22.md).
No routine operation writes a second copy of a store (the layout compaction
trigger deleted, the snapshot captured in one pass); restore inside its
budget; the store measured by object kind and its largest avoidable part
removed. Stations S0 to S7. Moving the tape off the host is the owner's and
is not in it.

## Live goal from 2026-11-22: the first design

The owner, 2026-11-22, on the design read back from the top: "great, this is
the plan for the next throughline". Goal:
[`definitions/choir-first-design-2026-11-22.md`](definitions/choir-first-design-2026-11-22.md);
design: [`design/first-design-2026-11-22.md`](design/first-design-2026-11-22.md).
One bucket of subjects that any account mentions; a capture attached to
subjects with no agent session; stories and a root Texture that predict, are
woken by what answers or surprises them, and are scored; a person's root
whose Texture is their edition; Autoradio as a cell desk. Stations F0 to F6.
The goal below continues beside it for the phone cutover and the search
changes in flight; its ontology track (events and entities as separate
kinds) is replaced by this one.

## Live goal from 2026-11-20 (evening): the Exact cutover and the ontology

The owner, 2026-11-20: "we need to be aggressive with the cutover from Swift
to exact, and aggressive with the ontology work for search events and
entities". Goal:
[`definitions/choir-exact-cutover-and-ontology-2026-11-20.md`](definitions/choir-exact-cutover-and-ontology-2026-11-20.md).
It supersedes the goal below. Two tracks: every page outside voice moves to
shared Exact code with nothing carried over from the Swift build; and the
semantic layer (events, entities, claims, outlets) is designed once and built
as one identity space that agents query from their cells, so a happening has
one story and the web is searched only for what is new.

## Superseded goal of 2026-11-20: Exact, search and entities

The owner, 2026-11-20: "we should make sure the /goal file is correct, then i
will start a new thread". Goal:
[`definitions/choir-exact-search-entities-2026-11-20.md`](archive/definitions/choir-exact-search-entities-2026-11-20.md).
It supersedes the night goal below, whose station statuses were never kept
and are not to be trusted. What is true at the handoff is in that file's
`start` block: vectors and the event layer are deployed, entities are not
built, the search gate is deployed and the paper is still over 1,000 web
searches a day, the signed-out phone work is deployed, and the owner's phone
had been in demo mode, which the owner wants removed.

State at 2026-11-20T14:05Z, after the overnight run: demo mode is deleted and
the phone carries `20af586d3`; the brief objective, search leads, the
embed-worker wake, gateway G1, entity station E2 and the re-ask holds are
deployed. Stopped for the owner: the Texture root desk, the snapshot stream
and the Exact Texture editor (each has a problem record); `owner_act_mode` is
held. The letter is
[`reports/overnight-exact-search-entities-2026-11-20.md`](reports/overnight-exact-search-entities-2026-11-20.md).

## Superseded: the night of 2026-11-19: Exact, vectors and learning, three tracks at once

Owner, 2026-11-19: "we need to do the full exact rewrite. make a throughline
goal doc to get this all done tonight"; "we need to get vectors in pgvector,
using embeddinggemma2"; "we need to review the traces and investigate all the
problems"; the calibration experiment "is something that we should do now".
Goal:
[`definitions/choir-night-exact-vectors-learning-2026-11-19.md`](archive/definitions/choir-night-exact-vectors-learning-2026-11-19.md).
Track X is the cutover below, which keeps its stations. Track V is the
corpus-first retrieval design with pgvector, stories first and one vector a
captured page. Track L reads the traces of every recurring failure and
redesigns and starts the calibration experiment (built on 4 November, never
started). State at 2026-11-19T13:50Z, nothing below is accepted until its
deployed proof is named in the goal file:

- **V.** The vector index is full (stories and captures, every row) and the
  ranked corpus search answers from it. A second embedder unit for queries
  is deployed (`2754468d2`, 19:52Z): recall at ten on the deployed search
  rose from 0.886 to 0.940 (bar 0.90). A query of 32 tokens or more was still slow on a busy host because
  the BLAS library ran twelve threads; both units now set its team size
  (`ad44370da`): longer queries take a median 0.26 s and host load fell
  from about 20 to about 4 (C164 true). The event layer is
  deployed (`4365f2ca3`) and joins captures to events through vectors
  (C160 true).
- **S.** Web searches: 4,700 a day against 1,000
  (`problems/web-searches-are-sent-without-asking-what-is-held-2026-11-19.md`).
  Fix 1, every web search passes the need test, is built on
  `lane/search-gate` and accepted by seat 2; fixes 2 to 4 follow.
- **X.** The Exact move is on main and deployed (`a8b603d22`, claim C155
  true): pages, sign-in, sync, mail, files, podcasts, the reader's content
  and the run sheet are shared code; voice and the deck are native. Nothing
  new is on a phone. The next shift is on main and deployed too (`62cb7f35b`): the open
  pages, a story reader and the notebook in shared code; Android lists the
  paper's stories and opens one. Open: a first launch showed a signed-out
  screen in one simulator run, cause not proved, so nothing is installed on
  the owner's phone (C162 true: the post-deploy proof run passed with its sign-out drill).
- **L.** The dated-switch deletions are deployed (`f3874a8bf`, C146 true).
  The experiment driver is on main (`463ec68f0`); the pilot started at
  13:58:36Z (three arms, thirty units; claims C148 to C150) after its smoke
  test's question was changed to ask for one new web search (C158 true).
  It paused itself before its third objective at 14:48Z: the paper's
  Devin calls were being refused for quota, and one of the six units so far
  is invalid because its run was switched to another model. It resumes,
  after a fresh smoke test, when the refusals stop. The ten
  objectives are on main (`calibration/e1/pilot-objectives.jsonl`).

## Live station (2026-11-18): Autoradio, the cutover from Swift to Exact

Owner, 2026-11-18: "only the voice stuff should be swift. the rest should be
exact... the whole point is the codebase is shared, using EXACT". Goal:
[`definitions/choir-autoradio-exact-cutover-2026-11-18.md`](definitions/choir-autoradio-exact-cutover-2026-11-18.md)
(stations X0 to X12, and K1 to K3 carried from the learning loop). State at
2026-11-18T12:50Z: the app's pages build and draw on an Android emulator with
nothing behind them; the first page (the paper) is being moved to TypeScript;
the app's own Exact loop takes a minute per edit and is being made fast; the
owner's iPhone runs `lane/autoradio-integ20`, which is on main since 2026-11-18.
The rule is in CLAUDE.md, Product. The station below is a checkpoint.

## Checkpoint (2026-11-18): Autoradio learns from its listener

Owner, 2026-11-17 night: the overnight work is the learning engine, takes are
built now, TestFlight this week. Goal:
[`definitions/choir-autoradio-learning-loop-2026-11-18.md`](definitions/choir-autoradio-learning-loop-2026-11-18.md)
(stations L1 to L10). State at 2026-11-18T10:15Z: settlement (L1 to L3) is
deployed and proven on the drill computer; the takes server (L7) is deployed and proven
on the drill computer; the notebook (L4, L5) landed as d21930b76 at 17:45Z,
deployed 18:07Z and proven on the drill computer at 18:10Z;
the phone build `lane/autoradio-integ19` was on the owner's phone and the
phone lanes were not on main (they landed later that day). What is built is in
[`current-architecture.md`](current-architecture.md). Incomplete: the owner
cleared it on 2026-11-18 for the cutover above, which carries its open work.
The station below is superseded by it.

## Superseded (2026-11-17 night): Autoradio overnight

Owner, 2026-11-17: one voice at a time, local retrieval for the on-device
model, the latest Exact on phone and Mac, a native Mac app, EmbeddingGemma 2
tried on device, and a page that is the radio. Goal:
[`definitions/choir-autoradio-overnight-2026-11-17.md`](archive/definitions/choir-autoradio-overnight-2026-11-17.md).
The goal of the 15th below was cleared by the owner on the 17th and is
superseded by it.

## Superseded (2026-11-15 night): Autoradio, the full experience

Owner, 2026-11-15 23:36Z, an overnight order: podcast clips, a podcast app, a
Reader, the DJ mixing news and clips, one play queue the DJ can edit, no
pills. Goal:
[`definitions/choir-autoradio-full-experience-overnight-2026-11-15.md`](definitions/choir-autoradio-full-experience-overnight-2026-11-15.md)
(its ledger beside it). State at 08:15Z on the 16th: the phone build holds
every lane and is installed, unheard on the device; staging serves the queue
desk (proven on d@e) and podcast clips (13 served, matched by an operator's
hand). Open and the owner's: the Jev entry point for automatic matching
([problem](problems/podcast-clips-landed-and-was-backed-out-ci-jev-entry-gate-2026-11-16.md)),
where the transcription worker and its key live
([problem](problems/podcast-worker-cannot-fetch-from-the-build-vm-proxy-only-egress-2026-11-16.md)),
and feeds reported by accounts
([assessment](problems/podcast-clips-review-did-not-converge-structural-assessment-2026-11-16.md)).

## Live station (2026-11-13, from 16:40Z): storage solutions, part 2

Owner, 2026-11-13: "Let's continue the storage solutions. Take them to the
point of diminishing marginal returns. We will return to autoradio after we
have a stronger foundation." Goal:
[`definitions/choir-storage-solutions-2-2026-11-12.md`](definitions/choir-storage-solutions-2-2026-11-12.md).
Lanes in motion: S4 (snapshots that cost the change), S5 (coalescing, fewer
corpusd calls per event), S7 (the sweep on a schedule) and the small guards.

## Live station beside it (2026-11-14): storage solutions, part 3, store once

Owner, 2026-11-14: "all these refactors and maybe more if you discover them
... should be key top priorities, because we really need to get our
infrastructure strong before we can ship auto radio anyway." Goal:
[`definitions/choir-storage-solutions-3-store-once-2026-11-14.md`](definitions/choir-storage-solutions-3-store-once-2026-11-14.md)
(`readiness: executable`, `now.status: working`). Design:
[`design/store-once-2026-11-14.md`](design/store-once-2026-11-14.md). Part 2
keeps S4, S5 and S7; its receipts fold and payload compression continue in
part 3. Autoradio waits behind both.

## Next station: Autoradio learns its listener (the four-stroke learning engine)

The core mechanism has a new statement,
[`learning-engine.md`](learning-engine.md): forecast, outcome, lesson, trust
(owner, 2026-11-13 and 2026-11-14). It replaces the precommitment-records and
PSA documents, now in [`archive/learning/`](archive/learning/README.md). It is
built first on Autoradio, then backported to Autopaper through the listener's
edition, then to self-development.

Owner, 2026-11-14: "we'll merge that PR, and then we'll get to work on it
from our main worker thread." Goal:
[`definitions/choir-autoradio-learning-engine-2026-11-14.md`](definitions/choir-autoradio-learning-engine-2026-11-14.md)
(`readiness: executable`, `now.status: working`, slice L0, the design
review). Design:
[`design/autoradio-learning-engine-2026-11-14.md`](design/autoradio-learning-engine-2026-11-14.md).
Run it with `/goal docs/definitions/choir-autoradio-learning-engine-2026-11-14.md`.
Its default is to run beside the storage stations: phone and local work never
wait, and a server landing waits only on a refused deploy.

Autoradio pass 1
([`definitions/choir-autoradio-pass1-2026-11-10.md`](definitions/choir-autoradio-pass1-2026-11-10.md))
stays the root for the app and is `blocked_incomplete` on owner items: the
install go and the TestFlight verdict. River has been registered on the
gateway since 2026-11-15T19:07Z and both Autoradio roles route to it first
([`reference/RIVER.md`](reference/RIVER.md), section 5).

## Storage solutions, part 2: history of the station

**Goal:** [`definitions/choir-storage-solutions-2-2026-11-12.md`](definitions/choir-storage-solutions-2-2026-11-12.md)
(`readiness: executable`, `now.status: working`; ledger
[`definitions/choir-storage-solutions-2-2026-11-12.ledger.md`](definitions/choir-storage-solutions-2-2026-11-12.ledger.md)).
Run it with `/goal docs/definitions/choir-storage-solutions-2-2026-11-12.md`.

The drain that made it the live station on 2026-11-12 has stopped (Node B
gained 6.7 GiB in the six hours to 05:35Z on 2026-11-13). Landed and deployed
overnight: the appender wedge fix, the root-time chunk check, sweep progress
that survives a restart, the tape write counters and the status scripts. The
footprint has not shrunk yet. Three lanes continue in the background: the
sweep walk (S7), coalescing after a day of counters (S5), and the chunk window
and cheaper snapshots (S4). `scripts/status-hourly` is the tripwire: a
fast-drain warning that is not a deploy, or a failed paper snapshot, makes
storage the live station again. Frame:
[`design/storage-pressure-frame-2026-11-12.md`](design/storage-pressure-frame-2026-11-12.md).

## Earlier station (2026-11-09 evening): Autopaper improvement, then one merged overnight mission

**Goal:** [`definitions/choir-autopaper-improvement-2026-11-09.md`](archive/definitions/choir-autopaper-improvement-2026-11-09.md)
(`readiness: executable`, `now.status: working`; ledger
[`definitions/choir-autopaper-improvement-2026-11-09.ledger.md`](archive/definitions/choir-autopaper-improvement-2026-11-09.ledger.md)).
Run it with `/goal docs/archive/definitions/choir-autopaper-improvement-2026-11-09.md`.

Owner, 2026-11-09: "Okay, one more key feature before we go into the auto
paper improvements", so the ordinary prompt path and its added features came
first and Autopaper is next, then Autoradio. The draft's "Decisions for the
owner" run on their recommended defaults until answered (No Blocking Asks).
S1, the source audit, started first (its report is read-only; its fixes are
orange); the paper's /health contention and its stale queue (D13) are S1
items.

**Tonight (2026-11-09):** the owner starts one merged overnight mission. It
bundles the remainder of the improvement goal above with the next Autopaper
mission, whose inputs are
[`design/autopaper-next-mission-handoff-2026-11-09.md`](design/autopaper-next-mission-handoff-2026-11-09.md).
Goal:
[`definitions/choir-autopaper-overnight-2026-11-09.md`](definitions/choir-autopaper-overnight-2026-11-09.md)
(`readiness: executable`). Run it with
`/goal docs/definitions/choir-autopaper-overnight-2026-11-09.md`. It
supersedes the improvement goal above as the live station: its audit is
this mission's wave 0 and its image stations are deferred.

**Autoradio goal file (drafted 2026-11-10, not executable until the owner reads it):**
[`definitions/choir-autoradio-pass1-2026-11-10.md`](definitions/choir-autoradio-pass1-2026-11-10.md).

**Next:** Autoradio, from
[`design/autoradio-mission-handoff-2026-11-09.md`](design/autoradio-mission-handoff-2026-11-09.md).
Every landing commit stays on expedite until the owner says Autoradio is
solid (CLAUDE.md).

**Tabled:** the Mac app work waits until later in the week (owner,
2026-11-09).

## Complete (2026-11-09): the ordinary prompt path

**Goal:** [`definitions/choir-ordinary-prompt-path-2026-11-09.md`](definitions/choir-ordinary-prompt-path-2026-11-09.md)
(`status: complete`). An ordinary research prompt reached a cited v2 in 78 s
on d@e (baseline 202 s). The owner's added features landed and were proved on
staging: appearance flow, account switcher, restart to update, and sandbox
pause and resume (drill passed on d@e at 1f2493123).

## Working behind the live station (2026-11-04): the modular architecture

**Goal:** [`definitions/choir-modular-architecture-2026-11-04.md`](definitions/choir-modular-architecture-2026-11-04.md)
(`readiness: drafted`, working; reviewed after the Devin review of the design). Run it with
`/goal docs/definitions/choir-modular-architecture-2026-11-04.md`.

Owner, 2026-11-04: "more modular is better"; every app and every desk is a
package, the kernels stay small, the desk protocol is locked; "This is a whole
mission here. Let's supersede the current metamission and make this a new
throughline." Supersedes the 2026-11-03 overnight metamission
(`definitions/choir-overnight-pd-then-selfdev-metamission-2026-11-03.md`,
superseded). Self-development is paused until the architecture has landed
(wave W8 resumes it).

Station 2026-11-08: finishing (F1 to F8 in the goal's now card). F1, F4 and F7
are done, F3 is partial (names gate at 502), and the install review for F2 is
on management's desk (4b63780ad). Left: F5 drills, F6 enforce flip, F8 Phase 8.

Station 2026-11-08 evening: F2 done; F6 closed with named gaps (ledger
2026-11-08, S3 deployed proof). Left: F5 drills (P4 Mail lease and router,
P5 partial, P7 strong lease and planted-bad) and F8 Phase 8. The paper's
publishing stall was fixed on the way (task slots ff071c344, newest-first
80f84616c, the paper never asks the owner e59ef0187).

**Queued after this mission (owner, 2026-11-08: "I want to finish this
mission first"), in order:** audit owner approvals (disclosure asks) on
ordinary, non-Autopaper computers; regressions in ordinary operation (for
example a prompt-bar prompt reaching research); UX issues; then the next
mission, Autopaper improvements.

## Paused / closed

- **Held (owner, 2026-11-15): the Take writer change, to revisit the week of
  2026-11-16.** `origin/lane/take-writer-land` (`fc7b270fd`, from the local
  branch `fix-take-writer-2` of 2026-11-10) puts the choice of writer for
  Texture take, verbatim fork and merge commits in one helper and adds tests
  and a source scan. Two seats accepted it as no behavior change. The owner
  is not sure the behavior it pins is the correct one ("i dont know that it
  has correct behavior but it is something important"). Do not land it. The
  revisit starts from what Take should do, then judges the branch.

Moved here from the live view on 2026-11-09 evening. Each status is the goal
file's own. Nothing is deleted; the goal files stay where they are.

- **Lean system** (2026-10-30), paused 2026-11-01. Goal:
  [`definitions/choir-lean-system-2026-10-30.md`](definitions/choir-lean-system-2026-10-30.md),
  `now.status: checkpoint_incomplete`. Stations L0 to L6 (disks, a smaller
  paper, crash recovery, docs, data system phase 2, off-host backup, loose
  ends).
- **Self-development, the apps feature-complete** (2026-11-03), paused
  2026-11-04 by owner order until the modular architecture lands; wave W8 of
  that goal resumes it. Goal:
  [`definitions/choir-selfdev-apps-feature-complete-2026-11-03.md`](definitions/choir-selfdev-apps-feature-complete-2026-11-03.md).
  Four stock arms, a Sonnet monitor per arm, `choir login`, `choir mcp
  install`, `choir texture export`. Feature list:
  [`design/apps-feature-complete-spec-2026-11-03.md`](design/apps-feature-complete-spec-2026-11-03.md);
  calibration seed:
  [`design/calibration-seed-2026-11-03.md`](design/calibration-seed-2026-11-03.md).
- **Store header/body split** (2026-11-02), closed: `now.status: complete`
  (2026-11-03). The claim held on read volume and failed on the median
  minute (4.1 to 46.8 MiB/min), named as a successor problem. Goal:
  [`definitions/choir-store-header-body-split-2026-11-02.md`](definitions/choir-store-header-body-split-2026-11-02.md).
- **Progressive delivery** (2026-11-03), closed on the owner's word,
  2026-11-04: "Yes, close pd. It works." Goal:
  [`definitions/choir-progressive-delivery-2026-11-03.md`](definitions/choir-progressive-delivery-2026-11-03.md).

## Superseded (2026-11-01): guest isolation

**Goal:** [`definitions/choir-guest-isolation-2026-11-01.md`](archive/definitions/choir-guest-isolation-2026-11-01.md).
I1 to I6 landed; I0's numbers are the header/body split's baseline.

Owner, 2026-11-01: "a thrashing guest shouldn't obstruct other guests";
"We should make this the next mission actually. Make a throughline."
Stations: I0 close the memory mission with numbers; I1 per-VM pressure in
the memory meter; I2 jail the paper; I3 disk I/O isolation; I4 disk space;
I5 network; I6 CPU and memory backstops. It supersedes the memory mission
([`definitions/choir-memory-optimization-2026-11-01.md`](archive/definitions/choir-memory-optimization-2026-11-01.md)).

## Superseded (2026-10-30): the data system build

**Goal:** [`definitions/choir-data-system-build-2026-10-30.md`](definitions/choir-data-system-build-2026-10-30.md).
Phase 1 landed on 2026-10-30: the fleet runs on PostgreSQL on the host and
SQLite in the computers; Store A, Store B and the guest Dolt workspaces are
deleted. Its phase 2 carries over to the lean system as L4 and L5. The frame,
[`design/choir-data-system-frame-2026-10-30.md`](design/choir-data-system-frame-2026-10-30.md),
stays the design source.

## Superseded (2026-10-30): data architecture selection


**Goal:** [`definitions/choir-data-architecture-selection-2026-10-28.md`](archive/definitions/choir-data-architecture-selection-2026-10-28.md)
(`readiness: reviewed`, Devin 381 accept). Owner, 2026-10-28: "the data
architecture remains the major bottleneck"; design for many hosts and about
100,000x; memory spikes were the killer. Process: census (memory-capped
planned job), owner budgets and hard gates (bounded peak memory first),
candidates with the incumbent as control, tape-replay bake-off, differential
shadow on d@e, ratify. Working hypothesis in
[`design/data-rearchitecture-2026-10-28.md`](archive/design/data-rearchitecture-2026-10-28.md).

## Superseded (2026-10-28): consolidate and scale

[`definitions/choir-consolidate-and-scale-metamission-2026-10-26.md`](definitions/choir-consolidate-and-scale-metamission-2026-10-26.md)
dropped by the owner; its terminal receipt lists what landed and what
carries forward.

## Settled (2026-10-26): self-development readiness, checkpoint_incomplete

Was: Active metamission (2026-10-24): self-development readiness

**Goal:** [`definitions/choir-selfdev-readiness-metamission-2026-10-24.md`](definitions/choir-selfdev-readiness-metamission-2026-10-24.md)
(`readiness: executable` on the owner's word; file review pending). Owner,
2026-10-24: "self-development is our priority"; "do all of the platform
upgrades that relate to self-development now"; "supersede our current one
and start the new one". Acceptance: the owner's loop run end to end on the
Reader app (a coding agent asks a test computer through the choir CLI,
engineering builds on current main, the owner approves, the change is
promoted to main and reaches every computer as the base). Stations: SR1 the
source follows the base (U1, U1b); SR2 app packages
([replan](design/app-packages-replan-2026-10-24.md)); SR3 the loop's gaps;
SR4 the one-home migration (doctrine I27); SR5 the Reader loop; SR6 the
first pass's carried items. Then the tent poles: app agents, an agentic
red-teaming loop, distribution. Cadence: switched-off slices share a deploy
wave; each is turned on for one test computer at a time.

**Now (2026-10-26 00:5x):** PD3 is complete (the Texture root desk and
master document, S1 and S2, live on b@c). The live station is
[T1a, the apps to a design bar](archive/definitions/choir-t1a-app-self-development-2026-10-26.md):
the Reader redesign awaits approval on b@c, then Slides, Files (Open with),
Calendar and Podcasts, with Synthetic DeepSeek and the Claude delegate
(live on b@c). SR9, propagating accepted changes by an internal mechanism,
is in investigation. Then T1c (the desktop redesign).

## Superseded (2026-10-24): the launch first pass

[`definitions/choir-launch-first-pass-metamission-2026-10-21.md`](archive/definitions/choir-launch-first-pass-metamission-2026-10-21.md)
landed and proved deploys through D44 and closed as superseded (terminal
receipt in the file). Its open items continue as station SR6 above.

## Active station (2026-10-20): LP S6, the commit gate

**Goal:** [`definitions/choir-lp-s6-commit-gate-2026-10-20.md`](definitions/choir-lp-s6-commit-gate-2026-10-20.md)
(`/goal` file, `readiness: reviewed`, verdict accept with edits). Under the
[ledger metamission](archive/definitions/choir-ledger-metamission-2026-10-13.md), station LP.

**Priority change (owner, 2026-10-20, [owner notes §28](reports/owner-notes-2026-10-14.md)):**
"yes, we should do the missions in order through app packages as recommended."
Order: S6 (what runs is what was approved), then S7-0 (every first-party app
becomes a package) with a frontend self-development drill on one rewrite
candidate in parallel, then rewrites of the weaker apps (not mail, settings,
autopaper or texture), one package at a time. This moves LP ahead of the
2026-10-14 order (efficiency, Autopaper scaling, then LP) and relaxes LP's edge
to L2a, LR and LU: S6 needs none of them. The foundations list and the
Autopaper work below continue alongside; nothing below is superseded.

**First slice:** S6-0, a release witness that joins decision, bundle, test
result, host-build digests, applied release and heads, and names each join as
compared at the gate or only recorded; proven by the go-served tracer drill on
staging. **Open for the owner (defaults in force):** whether a failing declared
test refuses the owner's own approval; whether to approve the closure or the
patch. Reading: [selfdev update architecture](archive/reports/selfdev-update-architecture-2026-10-15.md),
the [S6 station definition](archive/definitions/choir-appdev-s6-commit-gate-full-release-2026-10-01.md),
and the S7 definition for what follows.

## Daytime work (2026-10-21, owner notes section 35)

The owner raised the priority of dual-model tool-call evaluation above the
SlidesApp rewrite, and of desk-wake delay: "the delays for waking a desk.
There should be no delays." Records:
[`problems/research-more-slow-and-hidden-2026-10-21.md`](problems/research-more-slow-and-hidden-2026-10-21.md)
(E6: the dispatcher's slots full and served in agent-id order, over a
store engine 96% busy; fix order inside) and
[`problems/tool-call-failures-dual-model-2026-10-21.md`](problems/tool-call-failures-dual-model-2026-10-21.md)
(T1 to T5, the census by model). Landed: Research more goes straight to
research, the toolbar's overflow menu, the deepseek-v4.1-flash and
gpt-6-luna pool (1 to 3), the dispatcher's oldest-due-first order, and
three store reads moved off scans. Next: measure the paper after each
deploy, then the remaining hot reads, then engine concurrency.

## Launch checklist (2026-10-21; first draft for owner review)

[`launch-checklist-2026-10-21.md`](launch-checklist-2026-10-21.md) is the
outer checklist: every launch feature and requirement in the intended order,
from the Apple developer account to the Autoradio app, by way of the voice
pipeline, self-development, accounts and the App Store submission (target
2026-10-31). Its phase 2 points at the security checklist below without
copying it. Revised the same afternoon after a three-model panel
(GPT-6.1-sol, Gemini 4 Argon, Devin): its batch plan is now the one
ordered list for both checklists, and its owner decisions OD-01 to OD-09
carry the YouTube research (Premium cannot be promised inside an embed).

## Security, density and architecture checklist (2026-10-21; owner: as soon as possible)

[`security-density-architecture-checklist-2026-10-21.md`](security-density-architecture-checklist-2026-10-21.md)
is the tick list for desk isolation, guest egress, memory and the app-desk
and scale-out architecture: each item says what is on main, on branches and
in plans, with **P0** items before launch and a suggested P0 order. It
found that the desk-cell confinement branch (landing order item 6 below)
existed only on the owner's iMac (pushed 2026-10-21 as
`land/desk-cell-confinement`), and two new problems:
[desk frame actions are not role-checked by the daemon](problems/desk-boundary-residuals-2026-10-21.md)
and [the jailer copies the shared store image per VM](problems/jailer-copies-store-image-per-vm-2026-10-21.md).
Owner direction: [owner notes §36](reports/owner-notes-2026-10-14.md).

## Overnight run (2026-10-20 → 10-21, owner notes section 32)

**Goal:** [`definitions/choir-overnight-research-oped-sources-2026-10-20.md`](archive/definitions/choir-overnight-research-oped-sources-2026-10-20.md)
(`readiness: drafted`). After the backup snapshot path lands: Research more
for every reader (logged out included), op-eds as connected Texture
publishing with an Opinion section, wave-1 schedules plus AT Protocol and
Fediverse leads, then the failure 15 carried patch and a two-arm frontend
self-development drill (Sonnet through the Claude delegate versus GPT-6
Luna) on test computers. S6 above stays the active LP station.

Status at 05:30 UTC on 2026-10-21: the backup snapshot path, Research
more (logged out), op-eds and the wave-1 and social rows (Taiwan included)
are deployed and proven; the two-arm drill ran (report:
[`reports/selfdev-two-arm-drill-imageapp-2026-10-21.md`](reports/selfdev-two-arm-drill-imageapp-2026-10-21.md)).
Owner notes section 33 changed the rest of the night: no more Luna arms;
Sonnet rewrites of Slides, Pdf, Epub, Podcast, Calendar and FileBrowser, one
at a time; and a durable fix for the backup verify through the tape segment
store, goal
[`definitions/choir-tape-segments-a2-repack-2026-10-21.md`](archive/definitions/choir-tape-segments-a2-repack-2026-10-21.md)
(round 5 and r1 landed; owner notes 34: the write flag is on for every
computer, repack next, legacy deletes gated on evidence and the owner's
yes; see its now card). The delegate's one-round build landed
(design/delegate-one-round-build-2026-10-21.md); the Sonnet rewrites
resume with SlidesApp.

## Earlier sections pruned (2026-10-30)

The foundations push (10-14 to 10-15), the 10-14 overnight status, the ledger
metamission, the re-engineering metamission and the 10-09 roadmap sections were
removed: they presented Dolt and Store B as live, and both were deleted in the
2026-10-30 data system cutover. They remain in the repo's version history.

## Persistent desks metamission (2026-10-11; drafted successors)

[`definitions/choir-persistent-desks-metamission-2026-10-11.md`](archive/definitions/choir-persistent-desks-metamission-2026-10-11.md)
(`readiness: executable`): one persistent research desk per document (PD1,
[station file](archive/definitions/choir-pd1-persistent-research-desk-2026-10-11.md))
is the worked example. Successor stations are drafted, not scheduled:
[PD2 sessions outlive runs](archive/definitions/choir-pd2-desk-sessions-outlive-runs-2026-10-11.md),
[PD3 Texture root desk](archive/definitions/choir-pd3-texture-root-desk-2026-10-11.md),
[PD4 computer controls computer](archive/definitions/choir-pd4-computer-controls-computer-2026-10-11.md).
Re-engineering (above) superseded parts of their sequencing; check its
decisions before starting any of them.

## Current Mission — Supervised App Development Metamission

[`definitions/choir-supervised-app-development-metamission-2026-10-01.md`](archive/definitions/choir-supervised-app-development-metamission-2026-10-01.md)
(`readiness: executable`, `now.status: working`) — **owner-approved
2026-10-01** after agentic-consensus review (5/5 convergent + 7/7
divergent; all required revisions applied in v3). Thirteen stations;
2026-10-04 three closed in one pass:

- **S0m** record-native messaging **complete** (boundary
  `s0m-to-next-transition-2026-10-04`; ask→report→resolve
  deployed-verified on trajectory `684ddcb1`; consume-marking `d61c9b1b`;
  reporter letter `reports/s0m-record-native-station-close-2026-10-04.md`).
- **S1a** host-boundary hotfix **complete** (boundary
  `s1a-to-s0b-transition-2026-10-04`; deployed refusal matrix PASSED —
  5/5 refusals incl. tap→tap FORWARD drop + forged-identity 403/405,
  5/5 legitimate flows green; reporter letter
  `reports/s1a-host-boundary-station-close-2026-10-04.md`).
- **S0** reality + boot timeline **complete** (boundary
  `s0b-boundary-close-2026-10-04` on the S0 station file; 10 probe
  receipts on disposable `computer-ac1808b4` + second disposable for the
  Go-effect re-run; two new problem docs: M9a route-projection
  owner-binding defect + selfdev ops-launch freeze-authority gap;
  builder-substrate decision narrowed to host-service vs
  privileged-builder-capsule).

- **S2** layering-runtime-from-release **CLOSED** (2026-10-05, terminal
  receipt `s2-station-terminal-2026-10-05`): all six acceptance criteria
  discharged at deployed-proof class on disposable `computer-6450a253`
  plus the owner computer — builder-produced no-reboot apply with
  built-bytes frontend join, CI-driven M9a push (run 37378327268,
  2/2 healthy, t2h=131s), six refusal fences, post-disposal+reboot
  base-absent refusal, GC-rooted private-store boundary, clean rollback.
  Consensus round 2: 6 approve / 1 send-back (sole send-back receipt
  completion only, discharged by fc/boot continuity pins). Contract
  slices landed: S2-e rollback atomicity, S2-d state-compat gate, S2-c
  provenance, S2-f builder join, S2-g CI wiring. Open residuals (problem
  docs, not blockers): post-swap guest restart loop, canonical-head
  bootstrap authority, platform-artifacts GC cadence (S0 — first sweep
  reclaimed 35.4GB on Node B). Next spine station per v5: S3 fast resume
  after SR/SA density work; parallel: S1 remainder + SO ops substrate.
- **SMG** management RLM cutover **CLOSED** (2026-10-06, spine receipt
  `smg-to-sa-transition-2026-10-06`): legs 1-3 passed on a fresh
  disposable (computer-0ca7656f, build 475902d7,
  `docs/evidence/smg-rlm-acceptance-disposable-2026-10-06.json`) via the
  deterministic `POST /api/texture/management-open` acceptance surface;
  deployed schema leg = management exactly `{desk_go_eval}`
  (computer-03335285). Named edge: re-run legs on the owner computer
  after SA slice 1 (incl. weak legs: cell-level unbound refusal +
  work settlement). New substrate defects handed to SA slice 1:
  delegated-report poisoned delivered-page listing + mint-no-start slot
  deadlock (fixed 01199fb1) + AppendEvent unbounded scan (fixed
  475902d7) + wake-outbox re-arm storm.
- **SA** agent density **working** (slice 0 deployed 9f6f369c; slice 0
  residuals landed 2026-10-07: delegated-report delivered-page fix
  `ca8c8c18` + apply-fence liveness-tolerant probe `19d7913e` +
  commit-bound push gate `68397ae7`; owner runs `19d7913e`. Slice 1
  storm convergence open; drain fixes landed `91e9c03b`/`29817fda`/
  `5eb63161`/`7a36713c`. Management-open wake race fixed `e9cd9fed`
  (problem doc `smg-management-open-invalid-transition-2026-10-07.md`);
  deployed-verified 2026-10-07 on fresh disposable `computer-e472d237`
  (legs 1-3 + bound report green, evidence
  `smg-rlm-acceptance-fix-verify-2026-10-07.json`).
  Owner-VM boot-loop incident (2026-10-07) → permanent recovery policy
  landed and deployed 2026-10-08 (`67729e07`): verified incremental
  checkpoints (`checkpointd`), typed vmctl admission, deposit upcast.
  Cadence/replay repaired-with-residual; admission awaits its staging
  refusal demo. Record:
  [`problems/sa-projection-base-watermark-never-refreshed-2026-10-07.md`](archive/problems/sa-projection-base-watermark-never-refreshed-2026-10-07.md).
- **SL** obligation terminality **working** (opened 2026-10-08, owner
  direction "proceed with mission next"):
  [`definitions/choir-appdev-sl-obligation-terminality-2026-10-08.md`](archive/definitions/choir-appdev-sl-obligation-terminality-2026-10-08.md)
  — enforce operational invariant O1 from the
  [operational invariants register](operational-invariants-register-2026-10-08.md)
  (draft, owner-approved set). Absorbs SA slice 1 (Management storm
  convergence). First slice: read-only obligation inventory.
- **SH** state homes **working** (opened 2026-10-08, owner direction
  "good policy and good ideas. Let's do it"):
  [`definitions/choir-appdev-sh-state-homes-2026-10-08.md`](archive/definitions/choir-appdev-sh-state-homes-2026-10-08.md)
  — enforce O21, a realization holds no unique state
  ([inventory](operational-invariants-register-2026-10-08.md)). Escrowed privacy key
  delivered to a computer's new realization (owner-ratified). Slice 1: typed
  `privacy_key_unavailable` refusal and prompt guest fatal-startup reporting.
Ordered ahead of the Autopaper work per owner direction 2026-10-01
("a good prerequisite to it").

## Parallel Mission — Jev / Supervision Metamission

[`definitions/choir-jev-supervision-metamission-2026-09-29.md`](archive/definitions/choir-jev-supervision-metamission-2026-09-29.md)
is still `working` but no longer the live entrypoint — the app-dev
metamission took spine position 2026-10-01 on owner approval. Its
station files and receipts remain valid; it resumes as parallel work or
is folded when its remaining stations intersect S1-S11.
## Parallel Mission — Texture Latency Cutover

[`definitions/choir-texture-latency-cutover-2026-10-01.md`](archive/definitions/choir-texture-latency-cutover-2026-10-01.md)
(`readiness: executable`, `now.status: working`) — owner-directed
2026-10-01: bound Texture editor request latency end-to-end (proxy resolve +
guest store + lifecycle snapshot). Three ordered cuts: trajectory-scoped or
version-memoized snapshot read, TTL-cached vmctl route resolution, and —
only if the timing matrix still fails — decoupling the objectgraph read
mutex from writes. Evidence map:
`problems/texture-latency-layered-evidence-2026-10-01.md`.
Independent of the capacity mission's substrate work; runs parallel.

## History (pruned 2026-10-14)

Older sections of this view (Gate 1 hardening receipts, the superseded
retired World Wire metamission, the RLM cutover and substrate "completed
definition" blocks, archived R-series receipts, draft successors) were
removed in the 2026-10-14 docs prune; they lived as status diary, not
authority. Landed station definitions are under
[`archive/definitions/`](archive/definitions/); the other removed material is
listed with reasons in [`archive/PRUNED-2026-10-14.md`](archive/PRUNED-2026-10-14.md)
and recoverable from Git history. Recorded problems are in
[`problems/`](problems/), evidence receipts in [`evidence/`](evidence/).
The superseded 2026-09-22 R-series roadmap is
[`world-wire-mission-stack-2026-09-22.md`](archive/world-wire-mission-stack-2026-09-22.md)
(kept only because AGENTS.md names it); sequencing now lives in this file
and [`reports/roadmap-sequencing-appdev-security-2026-10-14.md`](archive/reports/roadmap-sequencing-appdev-security-2026-10-14.md).

## Graph Rule

[`mission-graph.yaml`](mission-graph.yaml) is discovery metadata; Definitions
own state, not Git history.
