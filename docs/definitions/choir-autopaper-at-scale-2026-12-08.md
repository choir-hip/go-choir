---
definition_version: 7
readiness: drafted
authority: 'the owner, 2026-12-08 (docs/design/owner-direction-autopaper-scale-and-learning-2026-12-08.md): "improving the data architecture of the auto paper is essential"; "we''ve long had the intention to scale up auto paper, not just 10x, but like 1,000,000x over time"; "perhaps scaling should be done with multiple vms and the right protocol for desk-to-desk comms across vms. this is how users agents would interact as well"; "the precommitment records protocol is of course correct. philosophically it includes other terms like psa and now ''four stroke learning engine''. every message must be a learning signal".'
review:
  reviewer: none (drafted; it is reviewed before it authorises red work beyond what the owner's own words already cover)
  frozen_ref: none
  verdict: none
  evidence_ref: none
start:
  captured_at: 2026-12-08T04:50Z
  source:
    canonical_ref: origin/main ae96e596f
    deploy_identity: the paper's guest on 2a7d6aadf (read 2026-12-08 04:26Z); home's and the site's host services unknown
  what_is_true_now:
    - The paper is one computer. Its store file is 81.9 GiB (87.9 GB), growing about 2.4 GiB a day, on a volume with about 36 GB available; about 40 percent of the file is indexes and page overhead. It appends about 159,000 tape events a day and its tape is 114.7 GiB of home's 141.6.
    - 'Its single SQLite writer is saturated: 116,061 waits totalling about 7.7 million ms in the five hours after its boot of 2026-12-07 22:38Z, a mean of about 66 ms, steady; events an hour fell from 6,827 to 4,197 as the stall grew. Its read pool was full.'
    - 'What it writes, measured over that boot (140,587 ops in 32,240 events): run memory 40.3 percent of ops; Texture revision batches about 22 percent, in which each revision writes 28 source-reference and source-entity rows; runtime events and telemetry about 23 percent. Polling is 5 to 10 percent (2.6 percent direct). So desk turns are about 85 percent of the paper''s writes, and moving intake out of the computer would remove almost nothing.'
    - Capture bodies and capture rows of a poll are already written on the host, not on the paper's tape. The source-reference rows are written by Texture revisions, not by intake.
    - Retention exists as two daily tape operations (some event kinds; finished runs' memory outside a 7-day window and the carry rule). Of 4.39 million run-memory entries, 2.1 million are held only by the rule that keeps the newest two runs of every document's agent whatever their age. Every other class has no delete rule. Deleting rows does not shrink the file, and a compaction copy cannot run on the paper's volume.
    - 'Under 2a7d6aadf the paper took a snapshot at 04:42Z on 2026-12-08, its first since 2026-11-26: 11 minutes 15 seconds, 20,968 chunks, tail of 2,110,965 events before it, and it kept publishing. The capture logs one line at its end and nothing at its start or while it runs.'
    - 'Three drafts, Standing undecided: docs/design/autopaper-data-architecture-2026-12-08.md, docs/design/desk-protocol-across-computers-2026-12-08.md, docs/design/learning-paper-edition-radio-2026-12-08.md. Two design reviews of the first said adopt with changes: its first step (intake out) is mis-ordered; its scorecard table would be a third store against docs/computer-ontology.md; a forecast settled by the recipient''s Feed fails rule 1b; no custodian is named for the knowledge that spans newsrooms; a story as an unbounded single writer and a fresh start gated only on a snapshot are unsafe as written.'
    - 'A pull door into a computer already exists and already faces strangers: the op-ed notice feed, polled by the paper every minute with no model call and committed to its own tape under a deterministic id. Nothing outside a computer can push a record into it.'
    - 'Unknown: whether one owner may hold two public_platform computers, and how a new one is given only a slice of the 253 sources; the cross-newsroom duplicate rate; the store''s composition by kind today (the last full reading is of 2026-11-23; none was run on a stalled paper); which event kinds hold the 8.8 GiB of events and who reads settled records; the price of a model call since the free session ended on 2026-12-04; memory free on each server for another paper computer.'
  worktrees:
    - path: the primary checkout
      status: unknown
      class: user_wip
      owner: the owner
      touch: forbidden
      recovery: leave in place
    - path: .lane/trees/next-stage-goals
      status: clean
      class: goal_candidate
      owner: the author of this file
      touch: goal_owned
      recovery: lane rm next-stage-goals after it lands
    - path: every other lane under .lane/trees
      status: unknown
      class: other_agent_wip
      owner: other agents and the lead of other sessions
      touch: forbidden
      recovery: leave in place
finish:
  deliver: The paper is several small computers that speak precommitment records to each other, each with a store that stays small, so that adding sources means adding a computer and no reader notices; and the 82 GiB file is gone.
  artifact: 'on main and deployed: retention rules as tape operations with forecast and outcome pairs exempt; run memory and source references written at a fraction of today''s rows; one accepted design; a second paper computer publishing from its own source slice; a mailbox in the corpus service with one record kind each way, settled from citations; and the first paper running from a fresh store built from a verified snapshot.'
  acceptance:
    - action: read the paper's daily store growth, its write-pool waits and its tape ops by kind for 72 hours after the retention and the two write reductions deploy, against the figures of 2026-12-08
      proves: the paper's own exhaust fell, by the amounts each station precommitted, and no forecast or outcome record was retired
      evidence_class: 'deployed proof on staging: the guest''s observability counters and a count of commitment records before and after'
    - action: rebuild the drill computer from its tape after the new retention rules have run on it, and compare the store witness with the live one
      proves: the new rules are deterministic from the tape, so a rebuilt store equals the live one
      evidence_class: deployed proof on staging, drill account only
    - action: read the paper's console during a snapshot capture
      proves: a capture in flight is visible at its start and as it advances, not only at its end
      evidence_class: 'deployed proof on staging: the log lines of one capture'
    - action: run a second paper computer on about 20 sources no other paper polls for 72 hours and judge every pair of stories the two published for the same event
      proves: two paper computers publish side by side on the front, and the duplicate rate with no protocol is a measured number
      evidence_class: 'deployed proof on staging: the count, with a hand sample of 30 judged pairs read against the model''s verdicts'
    - action: with the mailbox deployed, send a notice from one paper to the other for each capture labelled as the other's event; read both tapes, the settlements and the duplicate rate over 72 hours
      proves: every message is one record on the recipient's tape, every message sent is settled by its settle-by time by a party that is neither sender nor recipient, and the duplicate rate fell by the factor precommitted
      evidence_class: deployed proof on staging; and on the drill account, three notices sent to a stopped computer arrive once each when it starts
    - action: build a fresh store for the first paper from its verified snapshot plus tail on a scratch computer, compare page digests and the witness, then swap it in on the owner's word and read publishing, the store size and the growth for 72 hours
      proves: the paper runs from a store of the stated size, and nothing a reader or a live story needs was lost with the old file
      evidence_class: deployed proof on staging, with the old file archived and not deleted
  rollback: 'each station is its own landing and reverts alone, with two exceptions stated before they are built: a retention rule that has run cannot restore rows to the store (the tape keeps them, and a rebuild from before the rule''s position returns them), and the fresh start is undone by swapping the archived file back. The second paper is undone by moving its sources back and stopping it. Mailbox rows are inert and records on tapes stay as history.'
  landing:
    required: true
    environment: staging
    required_receipts:
      - pushed_commit
      - ci
      - deploy
      - deployed_acceptance
value:
  better_means: the paper's own exhaust per unit of the world it captures goes down (today about 470 KB of log for an 80 KB capture), the single writer stops being what limits publishing, and the cost of adding sources becomes the cost of adding a small computer
  goodharting_would_be: a store made small by deleting the forecast and outcome pairs the learning engine runs on; write counts cut by dropping rows a reader needed; a second paper that publishes duplicates and is called scale; a mailbox whose messages are settled by their own sender or recipient, or carry a probability nothing settles; a duplicate rate judged only by a model and never read by hand; a fresh start that passes because nobody looked for what the old file held; intake moved out of the computer because it was designed first, though it is a twentieth of the writes
homotopy:
  realism_axis: 'how many paper computers and how much crosses between them: one paper with less exhaust; two papers sharing nothing but the corpus; two papers and one record kind each way; then every kind, strangers, and intake as one more sender. The address form desk@unit and the record''s fields are the same at every step'
boundaries:
  mutation_class: red throughout for code (Texture canonical writes, tape and evidence, the store, guest-security paths for the mailbox's pull); green for the design; black for the swap of the paper's store, for deleting the archived file and for anything that spends on a second paper's model calls, each the owner's act
  authority_sources:
    - the owner's words in authority and owner_rulings, kept in docs/design/owner-direction-autopaper-scale-and-learning-2026-12-08.md
    - 'docs/learning-engine.md: the two rules, which the protocol must pass'
    - 'docs/computer-ontology.md: commitments are objects on the tape, never a third store; shared content lives behind the corpus service'
    - the three drafts and the two design reviews as evidence, not authority
    - 'CLAUDE.md: Desks, Delivery (no limits on our own model calls; one Jev call per job), Restarts'
  must_preserve:
    - no retention rule retires a forecast, its outcome, a lesson or a score; retention is a tape operation or a function of the head sequence, never of wall time
    - 'a rebuilt store equals the live one: the whole-store witness still matches after every new rule'
    - 'nothing outside a computer writes into it: the recipient pulls, and the guest stays the only writer of its tape'
    - one custodian per data kind per computer; no remote read of another computer's store
    - a message is valid only with a probability about an outcome its sender cannot write, a named settler that is neither sender nor recipient, and a settle-by time
    - 'no switch: the mailbox''s refusal of a message with no forecast is a correctness refusal; no allowlist gates a newsroom'
    - no rate limit on our own model calls; fewer calls come from fixing the caller
    - the paper is never rebuilt, swapped or stopped without the owner; adversarial drills run on the drill account only
  excluded:
    - intake out of the computer, until the mailbox carries real traffic (station I1, later)
    - 'capture bodies to S3 as the truth (owner, 2026-12-08: no rush)'
    - 'publisher feeds signed by the publisher, earned reach, an organisation''s private scope: later missions'
    - a worker process per beat in place of a computer per newsroom
    - replicating the paper's store between servers (the durable hosts mission, after station F1 here)
    - 'the paper''s learning: attribution, do-say scores, the front page''s score (docs/definitions/choir-learning-trust-2026-12-08.md)'
  protected_surfaces:
    - Texture canonical writes and the revision batch
    - the tape, retirement operations and the replay that applies them
    - 'the store: run memory, the object graph, the witness'
    - the snapshot producer
    - the corpus service's routes and the relay list; the guest's platform poll
    - vmctl, for a second public_platform computer
stations:
  - id: R1
    name: retention as tape operations
    scope: new retire groups for the event kinds nothing reads after a few days, and an age cap on the rule that keeps the newest two runs of every document's agent; commitment records and everything the learning engine reads are exempt by kind, tested; each rule's reader audit is written before the rule (standing question 4). First a store composition reading at a quiet hour to say which kinds hold the bytes
    class: red
    review: two seats
    depends_on: []
    carrier: none yet
    status: pending
  - id: W1
    name: run memory written once a turn
    scope: 'run memory is 40 percent of the paper''s tape ops (about 233,000 message rows a day): a turn''s entries are written as one op, or fewer, with what reads them (the carry, the cost page, a resumed run) unchanged'
    class: red
    review: two seats
    depends_on: []
    carrier: none yet
    status: pending
  - id: W2
    name: source references written when they change
    scope: 'a Texture revision writes 28 source-reference and source-entity rows whether or not the sources changed: a revision writes only the rows that differ from the document''s last, and readers see the same set'
    class: red (Texture canonical writes)
    review: two seats
    depends_on: []
    carrier: none yet
    status: pending
  - id: P1
    name: the snapshot capture says it started
    scope: a line at the start of a capture and progress lines while it runs, and the same in the observability answer, so a capture in flight is not read as a stall
    class: orange
    review: one seat
    depends_on: []
    carrier: none yet
    status: pending
  - id: G1
    name: one accepted design
    scope: 'the data architecture and the protocol drafts revised into one design with both reviews'' changes: the second paper before intake; the scorecard as a projection of tape objects; forecasts settled by citation and never by the recipient; a named custodian (a desk of record) for merges and for knowledge that spans newsrooms; a bound on a story''s capture set; the fresh start gated on a restore; the root Texture at each level, one per newsroom, and the paper''s root one level up reading only what newsrooms publish. Then both design seats and the owner''s verdict on its decisions'
    class: green
    review: two design seats
    depends_on: []
    carrier: none yet
    status: pending
  - id: X0
    name: 'phase 0: a second paper computer'
    scope: a second paper computer under the platform's owner on a disjoint slice of about 20 sources, rehearsed first on the drill account; 72 hours; the duplicate rate measured by one offline Jev call over the window and a hand sample; write waits, memory and disk per newsroom read beside it. It waits for the snapshot currency and disk alarms of the durable hosts mission (its station A2) to be live
    class: red (vmctl; a second public_platform computer), and the owner's act for the paper
    review: two seats for any code; none for the run
    depends_on:
      - P1
    carrier: none yet
    status: pending
  - id: X1
    name: 'phase 1: the mailbox and one kind each way'
    scope: a mailbox table in the corpus service with post and pull routes and the forecast-field refusal; settlement of platform facts at settle-by; a third platform poll and an outbox in the guest; a story claim published at story open and read by the other newsroom's intake shortlist; a notice out and a decline back, both settled by the corpus service from citations
    class: red, with the Security-Effect trailers
    review: two seats
    depends_on:
      - G1
      - X0
      - R1
    carrier: none yet
    status: pending
  - id: F1
    name: the first paper starts afresh
    scope: a new store for the first paper built from a verified snapshot plus tail, proved equal on a scratch computer and by a restore, swapped in on the owner's word; the 82 GiB file archived, its deletion a separate owner act; what the old file held that the new one lacks is listed before the swap
    class: black
    review: two seats and the owner
    depends_on:
      - R1
      - W1
      - W2
      - X0
    carrier: none yet
    status: pending
  - id: I1
    name: intake out of the computer (later)
    scope: 'the fetch, the schedule and the wake leave the paper''s computers for a host worker that is one more sender of notices through the mailbox; named here so it is not built first: polling is 5 to 10 percent of the writes'
    class: red
    review: two seats
    depends_on:
      - X1
    carrier: none yet
    status: pending
decisions_for_the_owner:
  - id: D1
    question: What is the first structural step?
    why: The data architecture draft's default was intake out of the computer; the same day's measurement and both reviews say it relieves almost nothing.
    options: a second paper computer on a source slice; intake out; the edition first
    default: a second paper computer first; intake is station I1, later
  - id: D2
    question: May a second paper computer be created under the platform's owner, and when?
    why: It adds a store, a tape and snapshots to a server whose disk is the standing risk, and its desks spend on model calls.
    options: after the alarms are live, on the lead's judgment; only on the owner's word; not until the first paper's store is small
    default: rehearse on the drill account now; the platform's second paper waits for the owner's word, and every other station proceeds meanwhile
  - id: D3
    question: How are newsrooms cut?
    why: It decides what routes a capture, and how costly a re-cut is.
    options: by source group; by topic; by language or region
    default: 'by source group first: it needs no judgment to route (the draft''s default)'
  - id: D4
    question: What hosts a newsroom once there are more than a server can hold as computers?
    why: A computer per newsroom stops at about 10 to 20 on two servers by memory and disk.
    options: a slim computer per newsroom; a worker process per beat; desk groups in one process
    default: a computer per newsroom now, on the owner's word of 2026-12-08; the question is put again with measurements before the tenth
  - id: D5
    question: The carrier between computers
    why: It decides whether a sleeping recipient can be reached and whether private requests stay private.
    options: a platform mailbox the recipient pulls; the shared graph only; direct calls into guests
    default: the mailbox (the draft's default)
  - id: D6
    question: Who signs a message?
    why: A computer off our servers cannot be vouched for by the platform's binding.
    options: the platform stamps the sender from its binding; computers sign from the first day
    default: the platform's stamp now; the signature field exists from the first day and is required before a computer off our servers may send (the draft's default)
  - id: D7
    question: Who is custodian of merges across newsrooms (two stories one event; two entities one)?
    why: No newsroom sees the whole; the corpus service stores and does not judge.
    options: a desk of record in a platform computer; the corpus service itself; none
    default: a desk of record, held by the first paper at the start (the draft's default)
  - id: D8
    question: What may a stranger send, and who pays for the recipient's model calls?
    why: A record costs nothing; the call it causes does.
    options: notices about published objects only; paid requests; open requests
    default: notices only until credits exist; then paid; unpaid requests declined by rule with no model call (the draft's default)
  - id: D9
    question: Does settled trust move a stranger's bounds by itself, and who may wake a sleeping computer?
    why: It is the fourth stroke applied to strangers, and a wake spends the recipient's money.
    options: bounds move automatically inside a ceiling the recipient's owner set, or only by owner act; wake by the same owner only, by anyone admitted, by nobody
    default: automatically inside the owner's ceiling; only the same owner may wake (the draft's defaults)
  - id: D10
    question: Is the scorecard a projection of tape objects or a new store?
    why: The ontology says commitments are objects on the tape, never a third store.
    options: a projection, rebuildable from tapes; a new permanent table that is the truth
    default: a projection; the records stay on each computer's tape and are exempt from retention
  - id: D11
    question: The fresh start of the 82 GiB file
    why: It is the only way to get the file small without a compaction copy, and it is irreversible once the archive is deleted.
    options: after retention, the write reductions and the second paper, from a verified snapshot proved by a restore; keep the file
    default: yes, in that order; the old file is archived and its deletion waits for a separate word
  - id: D12
    question: What is the root Texture when the paper is several computers?
    why: The owner asked; it decides who owns the front's steering and prediction.
    options: one root over everything; a root per newsroom only; the same thing at each level, with the paper's root one level up in a platform computer reading only what newsrooms publish
    default: the same thing at each level (the learning draft's default); G1 writes it down and the learning mission builds on it
owner_rulings:
  - 'on': '2026-12-08'
    decision: Autopaper is its own system, for a million times today's scale
    said: I want to note cognitively the importance of this work right now, that improving the data architecture of the auto paper is essential. Now, I've kind of been making a mistake, we could call it an intentional mistake, to try to keep auto paper relatively similar structurally to the user VMs. And it's not true at all, right? It should be designed specifically, but that was just because I wanted to build a kind of arbitrary or flexible system. And auto paper is like the test of autoputer in that sense. But now that we're thinking about it, really, we've long had the intention to scale up auto paper, not just 10x, but like 1,000,000x over time, right? This is meant to be this global OSINT system for the people.
    read_as: 'the paper is designed as the platform''s own data system. Read with the next ruling: it grows by adding computers, so ''designed specifically'' is not read as leave to build a different runtime.'
  - 'on': '2026-12-08'
    decision: the paper scales as several computers with one protocol
    said: perhaps scaling should be done with multiple vms and the right protocol for desk-to-desk comms across vms. this is how users agents would interact as well
    read_as: the owner said 'perhaps'; the lead takes it as the direction because the next ruling builds on it. One protocol is designed once, for our own newsrooms and for strangers.
  - 'on': '2026-12-08'
    decision: the protocol is the precommitment record; every message is a learning signal
    said: the precommitment records protocol is of course correct. philosophically it includes other terms like psa and now 'four stroke learning engine'. every message must be a learning signal
    read_as: no new wire format; a message with no forecast, no settler or no settle-by time does not cross
  - 'on': '2026-12-08'
    decision: the paper's computer is slim; the tape is cold storage
    said: shouldn't the paper VM be slim, and then most of the data just goes into Postgres eventually, and then we have the tape as cold storage, and then we just have a recent segment of the tape.
    read_as: 'stations R1, W1, W2 and F1. ''Most of the data goes into Postgres'' is read against what was then measured: what fills the store is the machinery''s own log, not published data, so the first work is writing and keeping less of it.'
  - 'on': '2026-12-08'
    decision: captured data and S3
    said: we don't need to rush about moving the capture data to S3 then.
    read_as: said on learning that captures are already outside the computer; bodies to S3 as the truth is excluded from this mission
  - 'on': '2026-12-08'
    decision: restoring the 82 GiB store is a special case
    said: restore doesn't need to work at 82 gigabytes ... the current situation is something that we can just deal with as a special case, as we then create a permanent, durable solution where we're never needing to restore 82 gigabytes.
    read_as: no station makes a restore work at 82 GiB; F1 builds a small store beside the old file and proves that one
  - 'on': '2026-12-08'
    decision: what the root Texture is with several paper computers
    said: this type of stuff is owned by the autopaper root texture, right? well, what does root texture mean with multiple autopaper vms?
    read_as: 'a question the owner put to the design, not a ruling: decision D12, answered in G1'
now:
  status: working
  slice: none in motion; R1, W1, W2, P1 and G1 have no dependency and may start in parallel lanes
  source_ref: origin/main ae96e596f
  deploy_identity: the paper's guest on 2a7d6aadf (read 2026-12-08 04:26Z); home's and the site's host services unknown
  candidate:
    id: none
    state: none
    ref: none
    base: none
    digest: none
    scope: []
  conjecture:
    id: AP-1
    calibration_claim: to be entered before execution
    claim: the paper's limit is the exhaust of its own desk turns on one writer, so writing less per turn and splitting the sources across two computers relieves it, and one notice and decline pair settled from citations is enough to bring cross-newsroom duplicates down by a factor stated before phase 1
    test: the write-pool waits and daily growth after R1, W1 and W2; the duplicate rate of phase 0 against phase 1 over 72 hours each
    edge: missing_oracle
    delta_o: a hand sample of 30 story pairs read against the offline Jev call that judges duplicates, since a model is otherwise the only judge of whether two stories are one event
    scope_if_supported: two paper computers under one owner on disjoint source groups; says nothing about strangers, about a tenth newsroom or about a newsroom cut by topic
    status: proposed
    evidence_refs: []
  decision:
    what: less exhaust first, a second paper computer second, the mailbox third, the fresh start fourth, intake later
    kind: architecture
    status: proposal
    evidence_ref: the three drafts of 2026-12-08 and the two design reviews of the data architecture; the tape-write measurement of 2026-12-08
    owner_ratification_ref: the owner's words of 2026-12-08 cover several computers and the precommitment record as the protocol; the order of stations and every default in decisions_for_the_owner are the lead's and unratified
  belief:
    believed_state: one paper computer with a saturated writer and an 82 GiB store growing 2.4 GiB a day, a snapshot taken at 04:42Z on 2026-12-08, three drafts and two reviews, and no code for any station here
    main_uncertainty: whether a second paper computer can be created with only a slice of sources, and how often two newsrooms open the same event
    next_observation: a store composition reading of the paper at a quiet hour; the rehearsal of a second paper on the drill account
  blocker_or_risk: 'the paper''s volume has about 36 GB available and the store grows 2.4 GiB a day: about two weeks, less whatever a second paper adds to the server'
  next_action: take the store composition reading, then start R1 and W1 in parallel lanes with their failure lists; start G1 beside them
---

# Autopaper at scale: several computers that speak precommitment records

Standing: undecided | kind: wanted | settled-by: nothing

The owner's words are in
[the direction](../design/owner-direction-autopaper-scale-and-learning-2026-12-08.md).
The drafts ([data architecture](../design/autopaper-data-architecture-2026-12-08.md),
[the protocol](../design/desk-protocol-across-computers-2026-12-08.md)) are
evidence; station G1 makes one accepted design of them.

## Why intake is not first

The data architecture draft put "intake leaves the VM" first. A count of the
paper's tape writes the same day found polling at 5 to 10 percent of them
and desk turns at about 85 percent, with run memory alone at 40 percent and
Texture's revision batches at 22. So the first work is the desks' own
exhaust (R1, W1, W2), and the first structural step is a second paper
computer polling its own slice, which needs no router.

## Order and what runs in parallel

- **Now, in parallel:** R1, W1, W2, P1, G1.
- **Then:** X0 after P1 and once the alarms of the
  [durable hosts mission](choir-durable-hosts-2026-12-08.md) are live.
- **Then:** X1 after G1, X0 and R1; F1 after R1, W1, W2 and X0.
- **Later, named:** I1 after X1.

The paper's learning (attribution, do-say scores, the front page's score,
the root's forecasts) is the
[learning mission](choir-learning-trust-2026-12-08.md). It shares two things
with this one: the rule that a message names a settler who is neither
sender nor recipient, and the answer to what the root Texture is (D12).

Effort, in agent-hours, from the drafts and not measured: R1 8 to 12 for the
first two groups; W1 and W2 unknown until their writers are read; P1 2 to 4;
G1 6 to 10 with its reviews; X0 2 to 4 and one owner act; X1 22 to 36; F1 6
to 10 and one owner act.
