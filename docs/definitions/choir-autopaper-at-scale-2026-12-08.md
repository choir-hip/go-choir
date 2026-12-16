---
definition_version: 7
readiness: drafted
authority: 'the owner, 2026-12-08 (docs/design/owner-direction-autopaper-scale-and-learning-2026-12-08.md): "improving the data architecture of the auto paper is essential"; "we''ve long had the intention to scale up auto paper, not just 10x, but like 1,000,000x over time"; "perhaps scaling should be done with multiple vms and the right protocol for desk-to-desk comms across vms. this is how users agents would interact as well"; "the precommitment records protocol is of course correct. philosophically it includes other terms like psa and now ''four stroke learning engine''. every message must be a learning signal"; "lets accelerate scaling the paper. the prerequisites are important. its all about the "object graph" -- learning trust. then we can scale tokens and sources"; "that would basically show a desktop for autopaper".'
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
    - 'Read again by the author of the 2026-12-08 restructure, at origin/main f5621382c: a computer''s account is held in an account set, which is one browser''s set of signed-in accounts, each member tied to its refresh session (internal/auth/account_set_store.go, types AccountSet and AccountMember). Whether the paper computer has an account of its own that could sit in such a set is not read here and is unknown. The owner, 2026-12-08: "currently we dont have the autopaper computer linked to my account".'
    - 'Read again at the same ref: the gateway''s default model lists carry swe-2-flash under the provider devin (cmd/gateway/main.go:224; internal/modelcatalog/catalog.go:288), not under OpenCode; the catalog comment gives its promotional end as 2026-12-04, which has passed (catalog.go:276-279). The same list also names one OpenCode model today, muse-spark-1.3-contributor-free (main.go:220); whether it is routed was not read.'
    - 'From the free-models investigator, read raw on 2026-12-08 in the vendor''s Zen documentation, Endpoints section, and not re-read by the author of this restructure: "Free-tier chat models require OpenCode; use paid models or Go from other clients." No live call was made and nothing is wired. The two named models, muse-ember-1.1-free and subq-savant-1.4-free, are therefore refused by the vendor''s own terms on the first check (station N12).'
    - 'From a second investigator''s read of the gateway''s journal (counts only, 2026-12-08, not re-read by the author of this restructure): since 05:26Z the devin provider has refused with "403 permission_denied (session or plan refused)", about 244 refusals since 05:00, and its breaker has re-tripped with doubling cooldowns all day; no gateway, catalog or provider change on origin/main in three days explains it, and pacing is not the cause. The paper''s calls went down the default pool''s fallback chain to the paid tail: at 23:00Z the gateway''s own line read Bedrock $21.14 of the owner''s $40 a day and River $3.18 of $10; another paid member (Synthetic, estimated about $21) has no cap. The free members were also refusing (circuit open). Why devin refuses is UNVERIFIED (a revoked session or an ended plan are the two readings).'
    - 'The first free-models investigator flagged, and this file carries as a flag and not a finding, that the devin lane is, in the catalog''s own comment, "one person''s Devin CLI session, an unofficial client of a private API" (internal/modelcatalog/catalog.go:487-488), which may be in the same risk class as the 2026-11-17 suspension. The same journal read found the logged cache share on devin miscounted: that provider''s input figure excludes cached tokens, so cached over input is inflated (about 9 to 12 percent true on 2026-12-01 to 2026-12-04 against the reported figure; an investigator''s reading, not re-read).'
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
  deliver: 'The paper is several small computers, each a client of the Autopaper object graph and speaking precommitment records to the others, each with a store that stays small, reachable as a desktop through a linked account; adding sources means adding a computer and no reader notices; and the 82 GiB file is gone.'
  artifact: 'on main and deployed: retention rules as tape operations with forecast and outcome pairs exempt; run memory and source references written at a fraction of today''s rows; one accepted design; the paper''s computer linked to an account and shown as a desktop; a second paper computer publishing from its own source slice on graph-level event identity (the graph mission''s station G1); a mailbox in the corpus service with one record kind each way, settled from citations; the first paper running from a fresh store built from a verified snapshot; then more sources and any added token supply.'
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
    - action: sign in to the account that holds the paper's computer and open its desktop, then read from an agent desk the same parameters and statistics that the desktop shows
      proves: the paper's computer is reachable as a desktop through a linked account, and what it shows is reachable agentically by a desk with a grant
      evidence_class: deployed proof on staging, drill account only before the paper itself
    - action: run a second paper computer on about 20 sources no other paper polls for 72 hours, on graph-level event identity, and judge every pair of stories the two published for the same event
      proves: two paper computers publish side by side on the front, and the duplicate rate with no protocol is a measured number
      evidence_class: 'deployed proof on staging: the count, with a hand sample of 30 judged pairs read against the model''s verdicts'
    - action: with the mailbox deployed, send a notice from one paper to the other for each capture labelled as the other's event; read both tapes, the settlements and the duplicate rate over 72 hours
      proves: every message is one record on the recipient's tape, every message sent is settled by its settle-by time by a party that is neither sender nor recipient, and the duplicate rate fell by the factor precommitted
      evidence_class: deployed proof on staging; and on the drill account, three notices sent to a stopped computer arrive once each when it starts
    - action: build a fresh store for the first paper from its verified snapshot plus tail on a scratch computer, compare page digests and the witness, then swap it in on the owner's word and read publishing, the store size and the growth for 72 hours
      proves: the paper runs from a store of the stated size, and nothing a reader or a live story needs was lost with the old file
      evidence_class: deployed proof on staging, with the old file archived and not deleted
  rollback: 'each station is its own landing and reverts alone, with two exceptions stated before they are built: a retention rule that has run cannot restore rows to the store (the tape keeps them, and a rebuild from before the rule''s position returns them), and the fresh start is undone by swapping the archived file back. The second paper is undone by moving its sources back and stopping it. Mailbox rows are inert and records on tapes stay as history. Linking the paper''s account is undone by unlinking it.'
  landing:
    required: true
    environment: staging
    required_receipts:
      - pushed_commit
      - ci
      - deploy
      - deployed_acceptance
value:
  better_means: the paper's own exhaust per unit of the world it captures goes down (today about 470 KB of log for an 80 KB capture), the single writer stops being what limits publishing, and the cost of adding sources becomes the cost of adding a small computer that is a client of the graph
  goodharting_would_be: a store made small by deleting the forecast and outcome pairs the learning engine runs on; write counts cut by dropping rows a reader needed; a second paper that publishes duplicates and is called scale; a mailbox whose messages are settled by their own sender or recipient, or carry a probability nothing settles; a duplicate rate judged only by a model and never read by hand; a fresh start that passes because nobody looked for what the old file held; intake moved out of the computer because it was designed first, though it is a twentieth of the writes; more sources or more tokens added before the prerequisites and the graph, so that the single writer and the duplicates are scaled up with them; a model route wired against its vendor's stated terms because it was free
homotopy:
  realism_axis: 'how many paper computers and how much crosses between them: one paper with less exhaust; two papers sharing nothing but the graph; two papers and one record kind each way; then every kind, strangers, and intake as one more sender. The address form desk@unit and the record''s fields are the same at every step'
boundaries:
  mutation_class: red throughout for code (Texture canonical writes, tape and evidence, the store, auth and session for the paper's account, guest-security paths for the mailbox's pull, gateway and provider calls for any token station); green for the design; black for the swap of the paper's store, for deleting the archived file and for anything that spends on a second paper's model calls or on a paid model, each the owner's act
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
    - 'no model route is wired against its vendor''s stated terms, and nothing is spent on a paid substitute without the owner''s word (the 2026-11-17 suspension is the reason; docs/problems/antigravity-login-suspended-2026-11-17.md)'
  excluded:
    - intake out of the computer, until the mailbox carries real traffic (station N10, later)
    - 'capture bodies to S3 as the truth (owner, 2026-12-08: no rush)'
    - 'publisher feeds signed by the publisher, earned reach, an organisation''s private scope: later missions'
    - a worker process per beat in place of a computer per newsroom
    - replicating the paper's store between servers (the durable hosts mission, after station F1 there, here N9)
    - 'the paper''s learning: attribution, event identity, do-say scores, the front page''s score (docs/archive/definitions/choir-learning-trust-2026-12-08.md, the graph mission)'
  protected_surfaces:
    - Texture canonical writes and the revision batch
    - the tape, retirement operations and the replay that applies them
    - 'the store: run memory, the object graph, the witness'
    - the snapshot producer
    - the corpus service's routes and the relay list; the guest's platform poll
    - vmctl, for a second public_platform computer
    - 'auth and session: the account set and the paper''s account (internal/auth/account_set_store.go)'
    - the gateway and its model lists, for any station that adds a model
stations:
  - id: N1
    name: run memory written once a turn (prerequisite)
    scope: 'run memory is 40 percent of the paper''s tape ops (about 233,000 message rows a day): a turn''s entries are written as one op, or fewer, with what reads them (the carry, the cost page, a resumed run) unchanged'
    class: red
    review: two seats
    depends_on: []
    carrier: lane k7-run-memory (builder started 2026-12-08; not landed)
    status: working
  - id: N2
    name: source references written when they change (prerequisite)
    scope: 'a Texture revision writes 28 source-reference and source-entity rows whether or not the sources changed: a revision writes only the rows that differ from the document''s last, and readers see the same set'
    class: red (Texture canonical writes)
    review: two seats
    depends_on: []
    carrier: lane k7-source-refs (builder started 2026-12-08; not landed)
    status: working
  - id: N3
    name: retention as tape operations (prerequisite)
    scope: new retire groups for the event kinds nothing reads after a few days, and an age cap on the rule that keeps the newest two runs of every document's agent; commitment records and everything the learning engine reads are exempt by kind, tested; each rule's reader audit is written before the rule (standing question 4). First a store composition reading at a quiet hour to say which kinds hold the bytes
    class: red
    review: two seats
    depends_on: []
    carrier: lane k7-retention (builder started 2026-12-08; not landed)
    status: working
  - id: N4
    name: the snapshot capture says it started
    scope: a line at the start of a capture and progress lines while it runs, and the same in the observability answer, so a capture in flight is not read as a stall
    class: orange
    review: one seat
    depends_on: []
    carrier: none yet
    status: pending
  - id: N5
    name: one accepted design
    scope: 'the data architecture and the protocol drafts revised into one design with both reviews'' changes: the second paper before intake; the paper as a client of the Autopaper object graph, with event identity and merges custodied by the corpus service (the graph mission''s G1); the scorecard as a projection of tape objects; forecasts settled by citation and never by the recipient; a bound on a story''s capture set; the fresh start gated on a restore; the root Texture at each level, one per newsroom, and the paper''s root one level up reading only what newsrooms publish. Then both design seats and the owner''s verdict on its decisions'
    class: green
    review: two design seats
    depends_on: []
    carrier: none yet
    status: pending
  - id: N6
    name: the paper's computer as a desktop through a linked account
    scope: 'the paper computer is held in an account that sits in the owner''s set of signed-in accounts (internal/auth/account_set_store.go), so signing in shows its desktop. The owner, 2026-12-08: "we already have linked accounts/ multiple sign on. so linking a paper account to a users account is natural." Later stations of this one, named not built: apps in that desktop for model configuration, parameters and statistics, each also a module a desk can call, and the same apps for any person''s edition parameters. A durable grant (who may administer a paper) is a later question (decision ND11). Rehearsed on the drill account first'
    class: red (auth and session)
    review: two seats
    depends_on: []
    carrier: none yet
    status: pending
  - id: N7
    name: 'phase 0: a second paper computer'
    scope: 'a second paper computer under the platform''s owner on a disjoint slice of about 20 sources, rehearsed first on the drill account; 72 hours; the duplicate rate measured by one offline Jev call over the window and a hand sample; write waits, memory and disk per newsroom read beside it. It waits for the prerequisites N1, N2 and N3, because nothing is scaled before the paper''s own writes are cut (owner, 2026-12-08: "the prerequisites are important"); for N6, because every newsroom computer belongs to the paper''s linked account; and for graph-level event identity (the graph mission''s G1) so that two computers do not mint two events and duplicate stories for one occurrence. OUTSIDE DEPENDENCY, in another file and not a station here: the snapshot currency alarm of the durable hosts mission (docs/definitions/choir-durable-hosts-2026-12-08.md, station A2) must be live before the second computer is created'
    class: red (vmctl; a second public_platform computer), and the owner's act for the paper
    review: two seats for any code; none for the run
    depends_on:
      - N1
      - N2
      - N3
      - N4
      - N6
      - G1
      - durable-hosts A2 (outside this mission)
    carrier: none yet
    status: pending
  - id: N8
    name: 'phase 1: the mailbox and one kind each way'
    scope: a mailbox table in the corpus service with post and pull routes and the forecast-field refusal; settlement of platform facts at settle-by; a third platform poll and an outbox in the guest; a story claim published at story open and read by the other newsroom's intake shortlist; a notice out and a decline back, both settled by the corpus service from citations
    class: red, with the Security-Effect trailers
    review: two seats
    depends_on:
      - N5
      - N7
      - N3
      - G1
    carrier: none yet
    status: pending
  - id: N9
    name: the first paper starts afresh
    scope: a new store for the first paper built from a verified snapshot plus tail, proved equal on a scratch computer and by a restore, swapped in on the owner's word; the 82 GiB file archived, its deletion a separate owner act; what the old file held that the new one lacks is listed before the swap
    class: black
    review: two seats and the owner
    depends_on:
      - N3
      - N1
      - N2
      - N7
    carrier: none yet
    status: pending
  - id: N10
    name: intake out of the computer (later)
    scope: 'the fetch, the schedule and the wake leave the paper''s computers for a host worker that is one more sender of notices through the mailbox; named here so it is not built first: polling is 5 to 10 percent of the writes'
    class: red
    review: two seats
    depends_on:
      - N8
    carrier: none yet
    status: pending
  - id: N11
    name: more sources and more token supply (last)
    scope: 'scaling past 253 sources and the token supply it needs, only after the prerequisites, the graph''s identity, attribution and do-say, and the mailbox: more sources arrive by adding paper computers, each on a slice, as clients of the graph. Token supply is whatever the owner then allows. Every station that adds a model route goes through the gateway''s catalog with its own review; no limit is placed on our own calls, and a provider''s real refusal is backed off from (CLAUDE.md, Delivery). Measured first: what the paper''s model supply is today (the devin lane has been refusing since 2026-12-08 05:26Z and the paper''s calls have gone down the fallback chain to paid members; see the start receipt), what each member costs per day and which of them has no cap, the price of a model call since the free session ended, the day''s calls by model, and how many captures a paper computer can take on its present supply. Also measured first: whether the devin cache share that status-paper-usage reports is right; it is not on the figures read, because that provider''s input count excludes cached tokens, so the share is inflated (investigator''s reading, journal counts of 2026-12-08, not re-read here)'
    class: red (gateway and provider calls where a route is added)
    review: two seats
    depends_on:
      - N1
      - N2
      - N8
      - G3
    carrier: none yet
    status: pending
  - id: N12
    name: 'temporary free models: muse-ember-1.1-free and subq-savant-1.4-free'
    scope: 'the owner, 2026-12-08 about 23:15Z, wanted these two OpenCode models added beside swe-2-flash, tested first and their limits learned. Gates, in order: (1) a reading of the vendor''s terms, (2) a test that they work through the route the gateway would use, (3) learning their limits so they are not overused. What was established, read raw on 2026-12-08 in the vendor''s Zen documentation by the investigator and not re-read by the author of this file: "Free-tier chat models require OpenCode; use paid models or Go from other clients." and, for Muse Ember 1.1 Free, that it is "free on OpenCode for a limited time. It''s only available in certain regions and has its own daily request limit." The wording about SubQ Savant and any quotation from the vendor''s terms of service came from a summarised fetch and are UNVERIFIED. Our gateway is a client other than OpenCode. NO LIVE CALL WAS MADE, so the owner''s "test that they work first" was NOT run: the general sentence was taken as sufficient reason to stop at gate 1, and gates 2 and 3 were not reached. Nothing is wired. The station is closed by the vendor''s stated terms, not by a failed test, and reopens only if the terms change or the owner decides after decision ND10. The 2026-11-17 suspension of a third-party use of a product''s free tier is the reason not to try. About swe-2-flash, which the owner expected to keep running: it is carried by the provider devin (cmd/gateway/main.go:224), its promotional end of 2026-12-04 has passed, and since 2026-12-08 05:26Z the gateway has logged that provider refusing (start receipt), so the premise that it keeps running does not hold today'
    class: red (gateway and provider calls), not started
    review: none while closed; two seats if reopened
    depends_on:
      - N11
    carrier: none
    status: superseded
decisions_for_the_owner:
  - id: ND1
    question: What is the first structural step?
    why: The data architecture draft's default was intake out of the computer; the same day's measurement and both reviews say it relieves almost nothing. The owner's later words put identity in the graph and the paper's own exhaust first.
    options: a second paper computer on a source slice; intake out; the edition first
    default: the prerequisites (N1 to N3) first, then the paper's linked account (N6) and graph-level event identity (G1), then a second paper computer (N7); tokens and sources last; intake is station N10, later
  - id: ND2
    question: May a second paper computer be created under the platform's owner, and when?
    why: It adds a store, a tape and snapshots to a server whose disk is the standing risk, and its desks spend on model calls.
    options: after the alarms are live, on the lead's judgment; only on the owner's word; not until the first paper's store is small
    default: rehearse on the drill account now; the platform's second paper waits for the owner's word, and every other station proceeds meanwhile
  - id: ND3
    question: How are newsrooms cut?
    why: It decides what routes a capture, and how costly a re-cut is. With deduplication in the graph (owner, 2026-12-08) it is a matter of load and not of avoiding duplicates.
    options: by source group; by topic; by language or region
    default: 'by source group first: it needs no judgment to route (the draft''s default)'
  - id: ND4
    question: What hosts a newsroom once there are more than a server can hold as computers?
    why: A computer per newsroom stops at about 10 to 20 on two servers by memory and disk.
    options: a slim computer per newsroom; a worker process per beat; desk groups in one process
    default: a computer per newsroom now, on the owner's word of 2026-12-08; the question is put again with measurements before the tenth
  - id: ND5
    question: The carrier between computers
    why: It decides whether a sleeping recipient can be reached and whether private requests stay private.
    options: a platform mailbox the recipient pulls; the shared graph only; direct calls into guests
    default: the mailbox (the draft's default)
  - id: ND6
    question: Who signs a message?
    why: A computer off our servers cannot be vouched for by the platform's binding.
    options: the platform stamps the sender from its binding; computers sign from the first day
    default: the platform's stamp now; the signature field exists from the first day and is required before a computer off our servers may send (the draft's default)
  - id: ND7
    question: What may a stranger send, and who pays for the recipient's model calls?
    why: A record costs nothing; the call it causes does.
    options: notices about published objects only; paid requests; open requests
    default: notices only until credits exist; then paid; unpaid requests declined by rule with no model call (the draft's default)
  - id: ND8
    question: Does settled trust move a stranger's bounds by itself, and who may wake a sleeping computer?
    why: It is the fourth stroke applied to strangers, and a wake spends the recipient's money.
    options: bounds move automatically inside a ceiling the recipient's owner set, or only by owner act; wake by the same owner only, by anyone admitted, by nobody
    default: automatically inside the owner's ceiling; only the same owner may wake (the draft's defaults)
  - id: ND9
    question: The fresh start of the 82 GiB file
    why: It is the only way to get the file small without a compaction copy, and it is irreversible once the archive is deleted.
    options: after retention, the write reductions and the second paper, from a verified snapshot proved by a restore; keep the file
    default: yes, in that order; the old file is archived and its deletion waits for a separate word
  - id: ND10
    question: What is the paper's token supply now, and what replaces the free models?
    why: The vendor's terms refuse the two named free models to a client other than its own, so the owner's plan for a temporary supply cannot be carried out as worded; and the premise that swe-2-flash keeps running does not hold today (the devin provider has refused since 2026-12-08 05:26Z and the paper's calls are on paid members, one of them uncapped). A paid substitute is spending, and third-party use of a product's free tier is the conduct behind the 2026-11-17 suspension; the devin lane may be in the same class.
    options: nothing; a paid model; the vendor's Go plan; restore the devin session if it was revoked; cap the uncapped paid member
    default: no change to production model configuration and nothing new is spent until the owner says
  - id: ND11
    question: Who may administer the paper through its desktop, beyond the owner's own account?
    why: Linking the paper's account to the owner's makes it reachable from the owner's sign-in; a durable grant to other people is a different act with its own risk.
    options: the owner's linked account only; named administrators by a durable grant; any person for their own edition's parameters only
    default: the owner's linked account only; a durable grant waits for the owner (the lead's reading of the owner's words, "(later)")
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
    read_as: 'stations N3, N1, N2 and N9. ''Most of the data goes into Postgres'' is read against what was then measured: what fills the store is the machinery''s own log, not published data, so the first work is writing and keeping less of it.'
  - 'on': '2026-12-08'
    decision: captured data and S3
    said: we don't need to rush about moving the capture data to S3 then.
    read_as: said on learning that captures are already outside the computer; bodies to S3 as the truth is excluded from this mission
  - 'on': '2026-12-08'
    decision: restoring the 82 GiB store is a special case
    said: restore doesn't need to work at 82 gigabytes ... the current situation is something that we can just deal with as a special case, as we then create a permanent, durable solution where we're never needing to restore 82 gigabytes.
    read_as: no station makes a restore work at 82 GiB; N9 builds a small store beside the old file and proves that one
  - 'on': '2026-12-08'
    decision: the paper's computer as a desktop, with apps for its parameters
    said: 'hmm, currently we dont have the autopaper computer linked to my account... maybe it should be, that would basically show a desktop for autopaper, giving autopaper app effectively a gui admin panel.... we can make apps for controlling eg model config and other autopaper parameters (later)'
    read_as: 'and: "then any user can have those apps control their autopaper edition parameters with the same thing. and indeed, as we are making autopaper a continuous learning system, showing all these parameters and statistics in the desktop and accessible agentically (in-repl, they can be used by arbitrary agent desks) is key." The lead''s reading: a paper computer is reachable as a desktop by its owner; its parameters and statistics are apps there and modules a desk can call; the same apps serve any person''s edition. Station N6.'
  - 'on': '2026-12-08'
    decision: the paper's account is linked to the owner's
    said: we already have linked accounts/ multiple sign on. so linking a paper account to a users account is natural.
    read_as: 'the lead''s reading: the paper has its own account, held in the owner''s set of signed-in accounts (internal/auth/account_set_store.go); every newsroom computer belongs to that account. A durable grant is a later question (decision ND11).'
  - 'on': '2026-12-08'
    decision: accelerate; the order is prerequisites, the graph and trust, then scale
    said: 'lets accelerate scaling the paper. the prerequisites are important. its all about the "object graph" -- learning trust. then we can scale tokens and sources and. yes, start another orchestrator. and note that i think our token bottleneck can temporarily grow, since we can keep running swe-2-flash while adding opencode new temporary free models muse-ember-1.1-free and subq-savant-1.4-free (test that they work first ofc; then we have to learn their limits so we dont overuse them)'
    read_as: 'the lead''s reading (about 23:15Z): the prerequisites are stations N1 to N3; the graph mission (docs/archive/definitions/choir-learning-trust-2026-12-08.md) is the second step; scaling tokens and sources is N11, last. The sentence ends at "and." in the words. The two free models are station N12, gated on the vendor''s terms, a test and their limits; the first gate failed (decision ND10).'
now:
  status: working
  slice: 'N1, N2 and N3 (the prerequisites) are in motion in lanes k7-run-memory, k7-source-refs and k7-retention, started 2026-12-08 and not landed; N4, N5 and N6 have no dependency and may start in parallel lanes. N7 waits for N1 to N3, N6 and the graph mission''s G1'
  source_ref: origin/main f5621382c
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
    test: the write-pool waits and daily growth after N3, N1 and N2; the duplicate rate of phase 0 against phase 1 over 72 hours each
    edge: missing_oracle
    delta_o: a hand sample of 30 story pairs read against the offline Jev call that judges duplicates, since a model is otherwise the only judge of whether two stories are one event
    scope_if_supported: two paper computers under one owner on disjoint source groups; says nothing about strangers, about a tenth newsroom or about a newsroom cut by topic
    status: proposed
    evidence_refs: []
  decision:
    what: 'less exhaust first (the prerequisites), then identity in the graph, then a second paper computer, the mailbox, the fresh start, and last more sources and tokens; intake later'
    kind: architecture
    status: proposal
    evidence_ref: the three drafts of 2026-12-08 and the two design reviews of the data architecture; the tape-write measurement of 2026-12-08
    owner_ratification_ref: the owner's words of 2026-12-08 cover several computers, the precommitment record as the protocol, the prerequisites first and tokens and sources last; the order of every other station and every default in decisions_for_the_owner are the lead's and unratified
  belief:
    believed_state: one paper computer with a saturated writer and an 82 GiB store growing 2.4 GiB a day, a snapshot taken at 04:42Z on 2026-12-08, three drafts and two reviews, three prerequisite builders started and nothing landed, and the free models refused by their vendor's terms
    main_uncertainty: whether a second paper computer can be created with only a slice of sources, and how often two newsrooms open the same event; whether the paper has an account that can be linked
    next_observation: a store composition reading of the paper at a quiet hour; the rehearsal of a second paper on the drill account
  blocker_or_risk: 'the paper''s volume has about 36 GB available and the store grows 2.4 GiB a day: about two weeks, less whatever a second paper adds to the server'
  next_action: land N3, N1 and N2 with their failure lists; take the store composition reading; start N5 beside them; the graph mission's G1 readings in parallel
---

# The newsroom: the prerequisites, then paper computers as clients of the graph

Standing: undecided | kind: wanted | settled-by: nothing

The owner's words are in
[the direction](../design/owner-direction-autopaper-scale-and-learning-2026-12-08.md).
The drafts ([data architecture](../design/autopaper-data-architecture-2026-12-08.md),
[the protocol](../design/desk-protocol-across-computers-2026-12-08.md)) are
evidence; station N5 makes one accepted design of them.

**Which file this is.** This file keeps the name and the stations of the
earlier "Autopaper at scale" mission (K7) and becomes the newsroom mission:
the paper's own writes, several paper computers as clients of the graph, the
paper's desktop, and tokens and sources last. The earlier "learning and
trust" file (K8) becomes the
[graph mission](../archive/definitions/choir-learning-trust-2026-12-08.md): identity, attribution,
dependability, nowcast and forecast, with the corpus service as custodian.
The owner, 2026-12-08: "the autopaper is really to be thought of as
secondary to the corpus graph".

## Prerequisites

These stations are infrastructure. They depend on nothing, they come first
(owner, 2026-12-08 about 23:15Z: "the prerequisites are important"), and
nothing later in either mission is scaled before they land.

- **N1 run memory written once a turn:** 40 percent of the paper's writes.
- **N2 source references written only when they change:** 28 rows per
  revision today.
- **N3 retention as tape operations:** the store stays small; forecasts and
  outcomes exempt.

Their builders started on 2026-12-08 in lanes `k7-run-memory`,
`k7-source-refs` and `k7-retention` (the carrier fields). Status is working,
not done: nothing has landed and none has a proof.

## Why intake is not first

The data architecture draft put "intake leaves the VM" first. A count of the
paper's tape writes the same day found polling at 5 to 10 percent of them
and desk turns at about 85 percent, with run memory alone at 40 percent and
Texture's revision batches at 22. So the first work is the desks' own
exhaust (N1 to N3), and the first structural step is a second paper
computer polling its own slice, which needs no router, and which needs
graph-level event identity so that it does not double the stories.

## What moved

Old ids are this file as drafted earlier on 2026-12-08 (stations R1, W1, W2,
P1, G1, X0, X1, F1, I1; decisions D1 to D12).

| Was | Now | Note |
| --- | --- | --- |
| R1 retention | N3 | now a prerequisite, in motion in k7-retention |
| W1 run memory | N1 | prerequisite, in motion in k7-run-memory |
| W2 source references | N2 | prerequisite, in motion in k7-source-refs |
| P1 snapshot says it started | N4 | the same station |
| G1 one accepted design | N5 | now also says the paper is a client of the graph |
| (new) | N6 | the paper's computer as a desktop through a linked account |
| X0 second paper | N7 | now depends on N1, N2, N3, N6 and the graph mission's G1, and names durable-hosts A2 as an outside dependency |
| X1 mailbox | N8 | now also depends on G1 |
| F1 fresh start | N9 | the same station |
| I1 intake out | N10 | the same station |
| (new) | N11 | more sources and tokens, last |
| (new) | N12 | the two free models, closed by the vendor's terms |
| D1 | ND1 | default changed to put the prerequisites and identity before a second paper |
| D2 to D6 | ND2 to ND6 | the same decisions |
| D8, D9 | ND7, ND8 | the same decisions |
| D11 | ND9 | the same decision |
| D7, D10, D12 | the graph file's GD7, GD8, GD9 | moved to the graph mission |
| (new) | ND10, ND11 | free-model replacement; who administers the paper's desktop |

The learning mission's stations and the old at-scale stations on the radio
desk, the edition and the message kinds (K8's R1, E1 and M1) are in the graph
file as G8, G9 and G10. The ruling on the root Texture, once here, is there.

## Order and what runs in parallel

- **Now, in parallel:** N1, N2, N3 (in motion), N4, N5, N6.
- **Ids beginning with G are stations of the graph mission; the same
  rule holds in both files, a cross-file dependency is written in
  `depends_on` with the other file's id.**
- **Graph step, in the other file:** G1 (event and story identity), G2
  (attribution), then G3 (do-say). N7 and N8 wait for G1.
- **Then:** N7 after N1, N2, N3, N4, N6 and G1, and once the alarms of the
  [durable hosts mission](choir-durable-hosts-2026-12-08.md) (its station A2, an outside dependency) are live.
- **Then:** N8 after N5, N7, N3 and G1; N9 after N3, N1, N2 and N7.
- **Last:** N11 after N1, N2, N8 and G3 (more sources and tokens); N12 is closed.
- **Later, named:** N10 after N8.

The paper's learning (identity, attribution, do-say scores, the front
page's score, the root's forecasts) is the
[graph mission](../archive/definitions/choir-learning-trust-2026-12-08.md). It shares two things
with this one: the rule that a message names a settler who is neither
sender nor recipient, and the answer to what the root Texture is (GD9), which
station N5 writes.

## The free models

The owner wanted two temporary free OpenCode models beside swe-2-flash,
tested first and their limits learned. The vendor's own documentation
refuses them to a client other than its own (read by the investigator,
quoted in the start receipt; not re-read here). Nothing is wired and no call
was made. Station N12 is closed and decision ND10 asks what replaces them,
with the default of nothing and no spend.

Effort, in agent-hours, from the drafts and not measured: N3 8 to 12 for the
first two groups; N1 and N2 unknown until their writers are read; N4 2 to 4;
N5 6 to 10 with its reviews; N6 unknown; N7 2 to 4 and one owner act; N8 22
to 36; N9 6 to 10 and one owner act.
