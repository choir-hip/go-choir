---
definition_version: 7
readiness: drafted
authority: 'the owner, 2026-12-08 (docs/design/owner-direction-autopaper-scale-and-learning-2026-12-08.md): "every message must be a learning signal"; "the paper itself needs an upgrade on its learning process... do we have docs for a plan for this? and user edition and autoradio desk learning needs to improve as well"; "for the paper, the goal is to learn do-say scores for entities and sources. thats basically the ''trust'' which gets learned for everything. indeed, the point is to learn trust. thats 4 stroke learning theory"; "the autopaper is really to be thought of as secondary to the corpus graph. the corpus graph is evolving towards nowcasting and forecasting the world. we learn dependability of entities, sources, and claims"; "deduping is an object graph level concern"; "its all about the "object graph" -- learning trust".'
review:
  reviewer: none (drafted; it is reviewed before it authorises red work beyond what the owner's own words already cover)
  frozen_ref: none
  verdict: none
  evidence_ref: none
start:
  captured_at: 2026-12-08T04:50Z
  source:
    canonical_ref: origin/main ae96e596f
    deploy_identity: the paper's guest on 2a7d6aadf (read 2026-12-08 04:26Z); home's and the site's host services unknown; the phone build unknown
  what_is_true_now:
    - 'From a read-only audit of the tree at 1d84a8e5b (docs/design/learning-paper-edition-radio-2026-12-08.md; nothing was run): the radio desk runs forecast, outcome and lesson and not trust; the paper forecasts only desk requests, the world settles nothing, and it learns nothing about a source, an entity, a story or its own front page; the edition is a topic list on the phone with no forecast.'
    - docs/learning-engine.md does not contain do-say. Its section 8 says of the radio that only the forecast is built, which is stale; its section 9 counts fourteen forecast sites where the audit counts 17, and says trust reads accuracy only, which has changed.
    - 'Of 21 kinds of message between desks, none passes all four checks (it carries a forecast; another party settles it; the result returns to the sender; it moves trust) and three pass three. Ask, Escalate, Feed, Decline, Report, lease requests and the install review are stated and never scored; Cast hypotheses, management''s round predictions and /api/precommit are settled by the recipient or the caller; the guard against self-settlement reads a field with no writer.'
    - 'Radio desk: one p_heard per segment, settled only by the listener''s end-of-segment act; lessons cite two settled claims and live in the notebook. A replayed skip stays false, nothing calls the take outcome, and nothing is forecast on the device. Whether lessons help has never been measured (ledger claim C120, open).'
    - 'Edition: the edition text sent to the DJ is hard-coded empty; candidates are the paper''s first 40 in the paper''s order; a story the phone places itself carries no forecast, so playing it teaches nothing.'
    - 'Paper: a capture records the feed it came through and the item''s address; its outlet is the domain of that address. Nothing records ''came through X, said by Y''. The graph has no claim node and no edge that says who said what. At least 10 of 253 sources are aggregators by name; 73 Telegram channels and 27 social accounts often relay (an estimate). The source table has no field for it.'
    - 'Paper: importance is one model''s 1 to 10 against a rubric, checked by nothing, and its rows are deleted after 14 days. Each change of the first page is recorded, so the front''s history can be scored. The root Texture is built, off by default, sent back six times, and predicts nothing.'
    - A say-do design of 2026-10-14 exists (docs/reports/claims-events-entities-ontology-2026-10-14.md) that no current document cites; only an offline lab was built from it.
    - 'Unknown: whether a real listener has settled any forecast and whether the notebook is deployed (the docs disagree; no ledger was read); how many independent sources carry an event today, and so whether 253 sources give enough breadth to settle anything (one reading: about half of publish holds were for fewer than two outlets); how many aggregator items already resolve to the original publisher''s address; whether the paper''s desks have enough settlements for the trust view to move anything. The audit''s line numbers came from search agents; ten were re-read by hand and held.'
    - 'Read again by the author of the 2026-12-08 restructure, at origin/main f5621382c (an event''s identity today): eventID(computerID, openingCaptureID) is a hash of the computer''s id, a zero byte and the opening capture''s id, with the prefix "ev-" (internal/agentcore/event_layer.go:296-299). It is called where no counted event matches, to open a new event for the computer (event_layer.go:723). So two computers that open an event on the same capture mint two different ids.'
    - 'From the event-identity investigator''s reading at the same ref (a reading by an agent, with its marked inferences kept as unknowns; not an accepted design): the event and its memberships are keyed by computer id and live in the guest''s store, not in the corpus service (internal/store/world_event.go:62-64,127; registry owner OwnerVMStore, registry.go:131-132). A capture''s id has no computer in it and is already shared within one owner (internal/sourcegraph/captures.go:166-168), so a second computer polling the same item sees it as repeated, and only new captures are queued for events (source_schedule.go:283,289). Joining offers the computer''s own 30 recent events and vector neighbours mapped through its own index (event_layer.go:490-505). A story''s id is made from the owner and the source document, minted per computer, and nothing links a story to an event (internal/platform/publication_versions.go:280). The corpus service knows nothing of events: an in_event edge is registered with no writer (registry.go:374; capture_ready.go:482).'
    - 'Two consequences the investigator names for two paper computers: corroboration is undercounted, because one occurrence splits into two events with one origin each (corroborated() needs two distinct counted origins, event_layer.go:158); and the neighbour and candidate-story queries filter by owner and computer (capture_ready.go:194), so management on one computer is never offered the other''s stories, and duplicate stories follow. The front page, Autoradio and the published-ask read the publication list, which has no deduplication (publication_front.go:209).'
    - 'Unknown, kept as unknowns from that reading: whether an export of events to the corpus service needs a tape commitment (events are store objects, not tape); whether existing events union safely; whether both paper computers would carry one owner id; the share of events minted rather than joined, and the counts of events and memberships on the paper today (live readings, not taken).'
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
  deliver: 'The Autopaper object graph is the primary object and says what is happening and what will happen: one identity for an event and a story however many computers saw it, the chain from a capture to its original publisher as edges, and a do-say score for every source, entity and claim that is settled by what happens next by someone else, readable by whoever it is about. The paper, the edition and the radio desk are readers of that graph, and they run the same loop.'
  artifact: 'on main and deployed: one group id per occurrence across computers (one occurrence seen by several computers is one group of linked graph events), with the corpus service as its custodian; a corrected docs/learning-engine.md; relayed_by and published_by edges on every new capture; a do-say table for original publishers settled by corroboration counted in host code, with a read route; the front page scored on the same table; the paper''s root forecasting what comes next; a trust stroke on the radio desk and a wired take outcome; an edition in which every story played settles a forecast; and every message kind passing the four checks or carrying no number.'
  acceptance:
    - action: 'with two drill computers on the drill account, give each a different outlet''s report of one occurrence, let each flush its events, then read the graph and both computers'
      proves: one occurrence has one group of linked graph events with two origins, both computers are offered the same group id for an unchanged group, read in one pass, on their next flush, and the number of Jev calls per flush equals the baseline
      evidence_class: deployed proof on staging, drill account only
    - action: 'run scripts/prove-autoradio-learning with a trust phase on the drill account: a lesson line whose forecasts do worse than the rest is retired by rule, a published take''s outcome reaches its publisher''s record, a replayed skip re-settles'
      proves: the radio desk runs all four strokes, and trust moves what the DJ and a voice are given
      evidence_class: deployed proof on staging, drill account only; ledger claim C120 settled from it
    - action: run a scripted listening session on the drill account that plays and skips stories of two topics, then read the notebook's record for each ask and the order of the next candidates
      proves: every story played is a settled forecast, the listener can read their own record, and the next order follows it
      evidence_class: deployed proof on staging and on a phone build, drill account only
    - action: 'read the object graph for a day of new captures: the share with a published_by edge, and a hand sample of 30 aggregator items checked against their original publisher'
      proves: a capture's chain to its original publisher is recorded as edges, and is right often enough to hang a score on
      evidence_class: 'deployed proof on staging: a count and a hand sample, the sample read by someone who did not write the extractor'
    - action: 'read the do-say route on staging for at least five original publishers: corroborated share, lead time, n of at least 30 each and an interval; and a hand sample of 30 settlements'
      proves: a source's reports are settled by independent original publishers counted once each in host code, and the settlements agree with a person's reading on at least 24 of 30
      evidence_class: deployed proof on staging; human inspection of the sample
    - action: 'read the same route for the day''s key events: sources per event, and for each whether the paper''s front carried it, at what rank and how early'
      proves: the front page is scored for coverage, rank and lead time against what many sources carried, by the same table that scores everyone else, with no term that penalises agreement
      evidence_class: deployed proof on staging, read on three separate days
    - action: read the root's forecasts of which events will be carried by many sources tomorrow, and their settlements a day later, for seven days
      proves: the paper forecasts coming news and prominence, and the corpus settles it
      evidence_class: 'deployed proof on staging: forecast and outcome pairs with a Brier score against the base rate'
    - action: run the audit's table again over the message kinds on the deployed code
      proves: each of the 21 kinds names a settler that is neither sender nor recipient, returns its score to the sender, and moves trust, or carries no number
      evidence_class: a test in CI that enumerates the kinds, and a read of one settled message of each kind on the drill account
  rollback: 'each station is its own landing and reverts alone. Attribution edges, identity edges, do-say rows and settlements are append-only and exempt from retention: a revert stops writing them and deletes none. Existing event ids are never rewritten, so a revert leaves each computer with the ids it has. A retired lesson line is restored by the listener in the notebook. The root''s forecasts change nothing a reader sees until a later mission lets the scores steer the front.'
  landing:
    required: true
    environment: staging
    required_receipts:
      - pushed_commit
      - ci
      - deploy
      - deployed_acceptance
value:
  better_means: the share of what is said in the system (by a desk, a source, a publisher, the DJ) that is later met by an outcome its speaker could not write, returned to the speaker, and used to decide what they are given next, goes up from none of 21 message kinds and no source at all; and the number of stories the paper publishes twice for one event does not grow with the number of computers that write them
  goodharting_would_be: 'a score for a relay and not for who said it; reliable scores for sources that only say safe things; corroboration counted from copies of one origin; n too small shown as a number; settlements written by a desk or a model and not by host code; a forecast added to a message that nothing can settle; a front-page score that rewards being different, or one tuned until the paper looks good; a trust stroke that changes a number nobody reads; the learning-engine page corrected and the code left as it is; identity made one by dropping the computer id from the hash and called deduplication, when events with different openers still split; a duplicate count taken only by a model'
homotopy:
  realism_axis: 'how slow and how hard to flatter the teacher is: a listener''s act in seconds; what a listener plays over a session; independent publishers over hours; the corpus settling a forecast of tomorrow. And how many actors: a handful of sources before all 253, sources before entities, internal scores before any shown to readers. And how many computers write into the graph: one, two on the drill account, then the paper''s newsrooms'
boundaries:
  mutation_class: red for code (the object graph's kinds and edges, tape and evidence, the desk protocol, the capture path's one model call); green for station G7; no black act is planned
  authority_sources:
    - the owner's words in authority and owner_rulings, kept in docs/design/owner-direction-autopaper-scale-and-learning-2026-12-08.md
    - 'docs/learning-engine.md: the four strokes and the two rules'
    - docs/design/learning-paper-edition-radio-2026-12-08.md as evidence, not authority
    - 'docs/computer-ontology.md: shared content lives behind the corpus service; commitments are objects on the tape'
    - 'CLAUDE.md: Product (page logic for the edition is written in Exact), Desks, Delivery (one Jev call per job)'
  must_preserve:
    - 'rule 1, both parts: the forecaster does not settle, and the one whose act is judged cannot write the outcome; host code settles, never a desk'
    - 'rule 2: nothing is held about an actor that it cannot read; a listener''s record is theirs to read and edit'
    - the paper's own stories never count as evidence for a source
    - a settled claim moves the originator's score, never the relay's; an original publisher is counted once however many relays carried it
    - 'no term in the front page''s score penalises agreement with what many sources carried (owner, 2026-12-08)'
    - listening never reaches the paper unless the person publishes
    - attribution, scores and settlements are append-only, carry when it was true and when it was recorded, and are exempt from retention
    - no named person is scored in public; no score is shown to readers in this mission
    - 'no new model call per capture: extraction rides the capture batch''s existing call, and a quote that does not match the capture is dropped'
    - 'an event''s or a story''s identity does not depend on which computer saw it, and no event id is rewritten or deleted; sameness is a retractable link, not an alias. One occurrence seen by several computers is one group of linked graph events; the group id can change when the group grows or splits; a reader holding an old id holds a valid event id, and a new read returns the group that event is in now'
  excluded:
    - 'claim nodes and entity do-say beyond shadow; scores read by story writing, source choice or the front''s order: the next mission, named'
    - 'reference outlets'' homepages captured with their rank; forecasts on the device for signed-out listening: later, named'
    - importance and coverage as outcome questions (docs/learning-engine.md, section 10)
    - 'the mailbox between computers (docs/definitions/choir-autopaper-at-scale-2026-12-08.md, station N8), which applies the same settler rule across computers'
    - 'story merging and a judge inside the corpus service, re-keying of existing events, identity across owners and sharding of sources: not in station G1'
  protected_surfaces:
    - 'the Autopaper object graph: its registry of kinds and edges, and event and story identity'
    - the capture path and the corpus service
    - the desk protocol lock and the reducer that applies records
    - the tape and the commitment records on it
    - the Autoradio settle route, the notebook and the take outcome
    - the phone app's shared Exact code for the edition
stations:
  - id: G1
    name: event and story identity in the graph
    scope: 'an event has one identity however many computers saw it, and the corpus service is its custodian. Today the id is made from the computer and the opening capture (internal/agentcore/event_layer.go:296-299). The investigator''s smallest design, a PROPOSAL this station must have design-reviewed before it builds: sameness stays a Jev judgement in the computer''s existing event flush and is not made a model call in the corpus service; the graph''s event id is a hash of the owner (the paper''s account) and the opening capture, without the computer; two openers for one occurrence stay two events joined by the same-occurrence relation (a retractable link asserted by both minting computers, read as a group whose id is the event of the smallest opener capture; the group id can change when the group grows or splits, and a reader holding an old id holds a valid event id); each computer exports its events and memberships one way and re-runnably, and the graph writes in_event edges and same-occurrence links and never writes into a computer; the flush''s one neighbours request also carries each neighbour''s graph event, so the one Jev question sees a wider candidate list with no new call; corroboration is counted over the graph; no event id is rewritten or deleted. Story identity (a story''s id is made per computer today and nothing links a story to an event) is read in this station''s failure list and merged only if the design says so. First the four live readings the investigator names are taken on the paper, read only'
    class: red
    review: two seats, after a design review
    depends_on: []
    carrier: 'designed and accepted in review (2026-12-09), in steps (docs/design/graph-event-identity-2026-12-09.md). Step 1a: a test that only new captures are queued for events (the premise of the design; yellow), landed as b2183ab79. Step 1b (host: graph event objects, export and read routes, owner-scope neighbours, purge; red) needs G2a commit 1. Step 1c (the corroboration count) needs G2a commit 2, the writer. Step 2 (guest export and the owner-scope ask; red). These deliver sequential identity only: a computer opening an event after another computer has exported its own. Two computers opening one occurrence at the same time is a separate design, accepted in review (docs/design/graph-event-sameness-2026-12-09.md), not built. Where the station text above differs (an owner-hash id, merged_into, aliases), the reviewed design governs: ev- ids are kept, no owner-hash id, joined through the graph'
    status: working
  - id: G2
    name: attribution as edges of the object graph
    scope: relayed_by and published_by on every new capture, written by host code in the corpus service; extraction of the original publisher from an aggregator's or a relay's item inside the capture batch's existing call; a source row says whether it is a relay; old captures are not backfilled. Key for trust learning and for the structure of the graph (owner, 2026-12-08)
    class: red
    review: two seats
    depends_on: []
    carrier: 'split. G2a (host-computed publisher identity from the stored address, a write-once attribution object per new capture, relayed_by and published_by edges) is designed and accepted in review (2026-12-09); commit 1 (the publisher key on the public suffix list, relay_kind, the edge kinds and store primitives; no writer) landed and deployed as 062de8d33; commit 2 (the writer) and G1 step 1b (the host routes) are built and in review. G2b (credit lines read from text, the wire fold, corrections) is deferred until the first acceptance reading. G2a alone does not finish G2. Nothing counts toward a score until G3''s re-fetch audit exists'
    status: working
  - id: G3
    name: dependability of sources, do-say
    scope: 'say: a capture''s report that an event happened. Do: at least N other original publishers carry it within H hours, counted in host code over the graph''s events, each origin once. A table of say, outcome and evidence captures, bi-temporal and kept; a read route with n, an interval and ''n too small'' where it is; for at least five original publishers'
    class: red
    review: two seats
    depends_on:
      - G1
      - G2
    carrier: none yet
    status: pending
  - id: G4
    name: the front page on the same table
    scope: 'for each key event (one many original publishers carry): did the paper''s front carry it, at what rank, how early; sources per event reported beside it. The front is a filter on the corpus and is scored as every source is. No term penalises agreement'
    class: red
    review: two seats
    depends_on:
      - G3
    carrier: none yet
    status: pending
  - id: G5
    name: nowcast and forecast on the graph
    scope: the graph's reading of what is being carried now, and the paper's root Texture stating forecasts of which events will be carried by many sources and how prominently, as precommitment records that host code settles from the G3 table; it is custodian of those forecasts and of nothing else, and sees totals, not captures. It follows the answer the design gives to what the root is across computers (decisions GD4 and GD9); that answer is station N5 of the newsroom mission, a station in the other file and so a cross-file dependency, written in depends_on with its id as the newsroom file does for G1
    class: red
    review: two seats
    depends_on:
      - G4
      - N5
    carrier: none yet
    status: pending
  - id: G6
    name: claims and entity do-say in shadow (later)
    scope: claim nodes (who said what, with the verbatim span) and do-say for entities, settled from later captures and marked not observable where the actor is not covered; internal only. Named so it is not lost; authored when G3 is proved
    class: red
    review: two seats
    depends_on:
      - G3
    carrier: none yet
    status: pending
  - id: G7
    name: the learning-engine page, corrected
    scope: docs/learning-engine.md gains do-say in the owner's words of 2026-12-08, attribution as structure, that the learning is learning on a graph, and the rule that every message is a learning signal with its four checks; sections 8 and 9 are rewritten from the audit, each line re-read in code before it is written, with the date of the reading
    class: green
    review: none
    depends_on: []
    carrier: a02c6d61d (docs/learning-engine.md corrected, 2026-12-09)
    status: landed
  - id: G8
    name: the radio desk's trust stroke
    scope: a lesson line whose forecasts do worse than the rest is retired by rule and one that holds is offered for promotion; the take outcome is called, so a publisher's record fills; a replayed skip re-settles; claim C120 is settled from the proof
    class: red
    review: two seats
    depends_on: []
    carrier: none yet
    status: pending
  - id: G9
    name: 'the edition: every story played is a settled forecast'
    scope: a story the phone places itself gets a baseline forecast (that topic's heard rate) on the person's computer, settled by the same act as the DJ's; the notebook shows each ask with its record; candidates are ordered by it. The page logic is Exact; the forecast and settlement are on the person's computer
    class: red
    review: two seats
    depends_on: []
    carrier: none yet
    status: pending
  - id: G10
    name: every message kind passes the four checks
    scope: 'one rule applied to all 21 kinds: a message names its settler when sent, the settler is host code or a third party, the score comes back at the sender''s next decision, and a message with no possible settler carries no number. Ask, Escalate, Feed, Decline, Report and lease requests get named settlers; recipients and callers stop settling; the self-settlement guard reads a field that is written; a test enumerates the kinds. The mailbox between computers (station N8 of the newsroom mission) applies the same rule'
    class: red (the desk protocol)
    review: two seats
    depends_on:
      - G7
    carrier: 'the failure list exists: 20 forecast-carrying message paths and 12 groups that carry no number; none passes all four checks. Slice 1 landed as 227c9c6a3 (test-only package internal/messagekinds: a table of the kinds, a test that enumerates them from code, and a ratchet of pinned failures). Slice 2 landed as b0f9c1257 (host code stamps who decides the outcome on verify_pass and judge_accepts round predictions, so the self-settlement guard has a writer; no live trust view reads these records yet, so the proof is unit tests and the deployed commit only). Slices 3 onward are not started'
    status: working
decisions_for_the_owner:
  - id: GD1
    question: What is the paper's first 'say'?
    why: It decides what is scored first and how soon a score means anything.
    options: a source's report that an event happened, settled by independent corroboration; an entity's dated commitment, settled by what it then does
    default: a source's report settled by corroboration; entity commitments second, in shadow (the draft's default)
  - id: GD2
    question: Are named people scored?
    why: A wrong score about a person is a harm a correction does not undo.
    options: sources and organisations only, internal; people in public roles too, under the October design's bar (verbatim quote, readings shown, right of reply)
    default: sources and organisations first, internal only; people later and under that bar (the draft's default)
  - id: GD3
    question: Who is custodian of attribution and scores?
    why: One custodian per data kind; whoever writes the score must not be whoever is scored.
    options: the corpus service on the host, append-only; a desk in the paper; the paper's root
    default: the corpus service on the host; append-only; exempt from retention; readable by whoever it is about (the draft's default; NOT in force, the owner left GD3 open on 2026-12-09, see owner_rulings)
  - id: GD4
    question: What is the root across several paper computers, and what happens to the root-desk code that is off today?
    why: G5 builds on the answer; the old code was sent back six times.
    options: the same thing at each level, replacing the old code; revive the old root desk; no root
    default: the same thing at each level; the old root-desk code is left as it is until the new root replaces it, then deleted (the draft's default; the same question as GD9)
  - id: GD5
    question: Does listening ever reach the paper?
    why: A listener's acts are the best teacher there is and are theirs.
    options: no; in aggregate; yes
    default: 'no: the paper''s teacher is the corpus, and listening stays on the person''s computer unless they publish (the draft''s default)'
  - id: GD6
    question: How many independent original publishers, within how many hours, settle a report as corroborated?
    why: Too few and a relay's echo passes; too many and 253 sources settle nothing.
    options: set from a first count of sources per event; fixed now
    default: N = 2 others within H = 24 hours until the first count of sources per event is read, then set once from it; both numbers are shown beside every score
  - id: GD7
    question: Who is custodian of merges across newsrooms (two stories one event; two entities one)?
    why: No newsroom sees the whole; the corpus service stores and does not judge. The owner, 2026-12-08, put deduplication in the graph ("deduping is an object graph level concern"), which weighs against a desk of one newsroom holding it.
    options: a desk of record in a platform computer; the corpus service itself; none
    default: 'the corpus service keeps identity and merge edges (the owner''s words); a model judgement of sameness stays in a desk''s existing flush, and a desk of record judges only a merge the flush cannot. The first draft''s default was: a desk of record, held by the first paper at the start. This is a reading and changes the draft''s default; the owner may restore it'
  - id: GD8
    question: Is the scorecard a projection of tape objects or a new store?
    why: The ontology says commitments are objects on the tape, never a third store.
    options: a projection, rebuildable from tapes; a new permanent table that is the truth
    default: a projection; the records stay on each computer's tape and are exempt from retention
  - id: GD9
    question: What is the root Texture when the paper is several computers?
    why: The owner asked; it decides who owns the front's steering and prediction.
    options: one root over everything; a root per newsroom only; the same thing at each level, with the paper's root one level up in a platform computer reading only what newsrooms publish
    default: the same thing at each level (the learning draft's default); station N5 of the newsroom mission writes it down and G5 builds on it
owner_rulings:
  - 'on': '2026-12-08'
    decision: the corpus graph is primary; the paper is secondary to it
    said: hmm, i realize that for the learning really we are doing graph learning. we need to think of it that way. the autopaper is really to be thought of as secondary to the corpus graph. the corpus graph is evolving towards nowcasting and forecasting the world. we learn dependability of entities, sources, and claims
    read_as: 'the lead''s reading: the system''s primary object is the corpus graph (the Autopaper object graph), not the paper. What is learned sits on the graph, on each entity, source and claim; a paper, an edition and a newsroom are readers of the graph and contributors to it. This file is organised around the graph and the newsroom file around the graph''s clients.'
  - 'on': '2026-12-08'
    decision: deduplication is a graph-level concern
    said: and how exactly are we divvying up the sources? having multiple desks shouldnt increase duplicate stories because deduping is an object graph level concern
    read_as: 'the lead''s reading: whether two events or stories are one is decided in the graph by its custodian for every newsroom at once. Today it is decided inside each computer (event_layer.go:296-299), so station G1 comes before a second paper computer; then dividing sources is a matter of load.'
  - 'on': '2026-12-08'
    decision: accelerate; the order is prerequisites, the graph and trust, then scale
    said: 'lets accelerate scaling the paper. the prerequisites are important. its all about the "object graph" -- learning trust. then we can scale tokens and sources and. yes, start another orchestrator. and note that i think our token bottleneck can temporarily grow, since we can keep running swe-2-flash while adding opencode new temporary free models muse-ember-1.1-free and subq-savant-1.4-free (test that they work first ofc; then we have to learn their limits so we dont overuse them)'
    read_as: 'the lead''s reading (2026-12-08 about 23:15Z): the prerequisites are the newsroom mission''s stations N1 to N3; this mission is the second step; scaling tokens and sources is the newsroom mission''s last. The sentence ends at "and." in the words. The free-model words are carried by the newsroom mission''s station N12.'
  - 'on': '2026-12-08'
    decision: every message is a learning signal
    said: the precommitment records protocol is of course correct. philosophically it includes other terms like psa and now 'four stroke learning engine'. every message must be a learning signal
    read_as: 'station G10: a message carries a forecast someone else settles, or carries no number'
  - 'on': '2026-12-08'
    decision: the paper, the edition and the radio desk each need a learning plan
    said: the paper itself needs an upgrade on its learning process... do we have docs for a plan for this? and user edition and autoradio desk learning needs to improve as well
    read_as: this mission; the audit found no current plan for the paper and none for the edition
  - 'on': '2026-12-08'
    decision: trust is the do-say score
    said: for the paper, the goal is to learn do-say scores for entities and sources. thats basically the 'trust' which gets learned for everything. indeed, the point is to learn trust. thats 4 stroke learning theory
    read_as: 'the product of the paper''s learning is a do-say score on each source and entity; the same holds for a desk, a publisher, another computer. Sources come first here and entities in shadow (decision GD1).'
  - 'on': '2026-12-08'
    decision: the root predicts what comes next
    said: likewise, we should learn to predict what news is coming next, which stories will be prominent. this type of stuff is owned by the autopaper root texture, right? well, what does root texture mean with multiple autopaper vms?
    read_as: station G5; the question of the root across computers is the owner's and is answered by a design (decisions GD4 and GD9)
  - 'on': '2026-12-08'
    decision: what the root Texture is with several paper computers
    said: this type of stuff is owned by the autopaper root texture, right? well, what does root texture mean with multiple autopaper vms?
    read_as: 'a question the owner put to the design, not a ruling: decision GD9, answered in the newsroom mission''s station N5'
  - 'on': '2026-12-08'
    decision: the corpus scores prominence
    said: the paper chooses the front page, but not randomly. we must beat the market for news front pages. and that means tracking the worlds events. so we can absolutely use the corpus ('the front page' is a filter on the corpus) to score prominence.
    read_as: 'station G4: the paper''s front is scored by the same measure as everyone else''s'
  - 'on': '2026-12-08'
    decision: agreement with many sources is the goal, not a bias
    said: what i mean is, of course we are measuring things over time. the autopaper front page is a commitment to cover the world's key events. the reason its all osint is its all stuff that is common knowledge. if we show wacky or boring stories on the front page why are we even doing it? so, we arent chasing the herd (other sources), we are following what is heard around the world. as we scale up we will be capturing more and more of the osint universe, but the key is that everything has multiple sources covering it
    read_as: 'and: "i think youre trying to solve for a bias which isnt there". Said to correct the lead, who had raised ''chasing the herd'' as a risk. No term in the front''s score penalises agreement; the measures are coverage, rank and lead time.'
  - 'on': '2026-12-08'
    decision: attribution is structure
    said: many of our current sources are themselves aggregators
    read_as: 'and: "indeed, we actually need to do a better job of extracting sources from sources"; when the lead filed that as a later item: "well, it actually isnt. its key for attribution and trust learning"; "and for structuring the object graph". Station G2 is first among the paper''s stations and writes edges of the Autopaper object graph, not a side table.'
  - 'on': '2026-12-09'
    decision: the acceptance reads one group of linked events with one group id; the attribution writer lands in its turn
    said: i agree with event-merge wording and attribution writer
    read_as: 'the lead''s reading, relayed by the interface. (1) The amendment proposed in question 1 of docs/design/graph-event-sameness-2026-12-09.md is approved: "one event id per occurrence across computers" becomes "one group of linked events with one group id, which can change as the group grows"; the host step of that design may land in its turn after its reviews. (2) The attribution writer (G2a commit 2, docs/design/graph-attribution-edges-2026-12-09.md) lands in its turn and writes on every new capture, the paper''s included. Not decided by these words: evidence custody, whose default stays in force.'
  - 'on': '2026-12-09'
    decision: 'podcast speakers are party to the discussion, not quoted by name (R17)'
    said: 'I think we don''t necessarily need to attribute statements to speakers. Just the fact that they are party to the discussion is enough for now.'
    read_as: 'the lead''s reading: speakers are episode-level or segment-level entities that are party to the discussion; no sentence-level attribution and no diarization step for now'
  - 'on': '2026-12-09'
    decision: 'corroboration, the first source and entity commitments (R20, interview: the owner chose the default in each)'
    said: 'GD6 corroboration = 2 other independent original publishers within 24 hours, then set once from the first count, both numbers shown beside every score. GD2 = sources and organisations only, internal; people later and only under the October bar. GD1 = a source''s report that an event happened is scored first; entity commitments second, in shadow.'
    read_as: 'the owner chose the default of decisions GD6, GD2 and GD1, as recorded in the rulings of that night'
  - 'on': '2026-12-09'
    decision: 'the root Texture when the paper is several computers (R21, interview: GD4 and GD9)'
    said: 'GD4 and GD9, the root Texture when the paper is several computers = "Yes, same at each level": a root per newsroom for its beat; the paper''s root one level up in a platform computer, reading only what newsrooms publish plus the scores, speaking to newsroom roots by records; the old root-desk code is replaced, then deleted.'
    read_as: 'the interview''s record of the owner''s choice of the default of GD4 and GD9'
  - 'on': '2026-12-09'
    decision: 'a redesign from the top, facts first (R22)'
    said: 'Okay, this is just revealing that we need to do a deeper redesign than I realized, and that''s fine. So I guess now we just need to do real investigating, fact-finding, and understanding, and then we have a draft design, and we have a bunch of questions to answer, and so on.'
    read_as: 'the lead''s reading: stage 1 facts, stage 2 a draft design, stage 3 the owner''s questions; the scoring stations are not built before that; identity and attribution edges go on'
  - 'on': '2026-12-09'
    decision: 'history, nowcast and forecast are precommitment records on the graph (R23)'
    said: 'And chiefly the history, nowcast, and forecast have to be committed through the 4-stroke learning engine pre-commitment records protocol via the RLM into the object graph.'
    read_as: 'the lead''s reading: the three tenses are precommitment records written by the RLM and stored as objects on the Autopaper object graph; a Texture revision renders them and is not their record of truth'
  - 'on': '2026-12-09'
    decision: 'the data structure on the graph, not a story format (R24)'
    said: 'just to be clear, the point is not to make every story follow any prescribed format, right? So the building the data structure in the object graph, that''s really what we''re working on right now. We''re not working at the level of the story style guide.'
    read_as: 'the lead''s reading: the three tenses and their records are a data structure on the graph and prescribe nothing about how a story is written or laid out'
  - 'on': '2026-12-09'
    decision: 'GD3, the custodian of attribution and scores, is OPEN; the owner did not rule it and no default is taken'
    said: 'Hmm, this is the design issue. I think we decided this sometime ago. The papers hierarchal structure is supposed to handle this. Scores are on the graph, but have to be given by agent desks because I don''t think deterministic code can do scoring safely anyway. Basically, scoring is a function done in the repl. Let''s dive deeper into this, it''s the essence of the paper desk rlm structure, with "root texture" — note that we are in the process of expanding this as we go to multi-vm paper. So there''s a lot of notes to make coherent here'
    read_as: 'the lead''s reading: GD3 stays open and its default line above is not in force; this conflicts with the value line and G3''s scope as written (settlements by host code), to be worked through with the owner before G3 is designed'
now:
  status: working
  slice: 'G7 landed (a02c6d61d) and G10 slice 1 landed (227c9c6a3) and slice 2 landed (b0f9c1257), with its fix forward in the same train as this line. G1 step 1a landed (b2183ab79) with the G1 step design. G2a commit 1 landed (062de8d33). G2a commit 2 (the attribution writer, with the fix forward of the key function) and G1 step 1b (the host side of event identity) land in the train that carries this line, both after two seats. The sameness design is accepted in review (docs/design/graph-event-sameness-2026-12-09.md); its steps are not built yet; they may land in turn after review (owner, 2026-12-09). Next: G1 step 1c, G1 step 2, the sameness host step. G8 and G9 not started. The newsroom mission is in motion in its own lanes'
  source_ref: origin/main a3f8f5d09 (2026-12-09)
  deploy_identity: the paper's guest on 2a7d6aadf (read 2026-12-08 04:26Z); home's and the site's host services unknown; the phone build unknown
  candidate:
    id: none
    state: none
    ref: none
    base: none
    digest: none
    scope: []
  conjecture:
    id: LT-1
    calibration_claim: to be entered before execution
    claim: 'independent corroboration counted in host code over graph-level events is a fair teacher for a source''s do-say: with 253 sources it settles enough reports that at least five original publishers get a score with n of 30 or more whose intervals separate some of them, and a person reading 30 settlements agrees with 24'
    test: the do-say route on staging after G3 has run for the time it takes five publishers to reach n of 30, and the hand sample
    edge: independence
    delta_o: count corroborating captures by their published_by edge and read a hand sample of 30 chains, since sources that look independent may be relays of one origin and would then confirm each other falsely
    scope_if_supported: reports that an event happened, by sources the paper captures, at today's breadth; says nothing about entities, about claims of fact other than occurrence, or about sources nobody else covers
    status: proposed
    evidence_refs: []
  decision:
    what: 'the graph first: identity and attribution, then do-say and the front, with the radio desk and the edition learning beside them'
    kind: architecture
    status: proposal
    evidence_ref: docs/design/learning-paper-edition-radio-2026-12-08.md, section 4; the event-identity investigator's reading at origin/main f5621382c, not yet an accepted design
    owner_ratification_ref: the owner's words of 2026-12-08 cover do-say as trust, attribution as structure, the corpus graph as primary, deduplication in the graph, the corpus as the scorer of prominence and no penalty on agreement; the order of stations and every default in decisions_for_the_owner are the lead's and unratified
  belief:
    believed_state: the radio desk runs three strokes; the paper and the edition run none that the world or a listener settles; an event's id depends on the computer that minted it; no message kind passes all four checks (a test on main pins the failures); the theory page is corrected (G7); no behaviour code for G1 or G2 is on main
    main_uncertainty: whether enough events are carried by two or more independent original publishers among 253 sources for corroboration to settle anything, and whether the smallest identity design holds when read against live counts
    open_owner_decisions:
      - 'evidence custody. Default in force: publisher identity is computed by host code from the stored address; an edge asserted by text is weaker; a sampled re-fetch audit is built in G3 and nothing counts toward a score until it exists'
      - 'relay_kind values for 253 registry rows await the owner''s read. No default needed: the values are set, the read is a check'
      - 'G8 and G9: not started'
    next_observation: the investigator's four live readings of the paper's events (read only); a count on the host of original publishers per event over one week, once G2's edges exist; before that, the share of aggregator items whose link already resolves to the original publisher
  blocker_or_risk: the writer and the host side of event identity are proved only by local tests and CI until the drill-account capture proof and the read-only count on the paper are done; evidence custody waits for the owner; the identity G1 delivers is sequential only until the sameness design is built and landed (the acceptance wording is decided, owner 2026-12-09)
  next_action: the deployed proofs of the writer (drill account, then a read-only count on the paper); G1 steps 1c and 2; the sameness host step; the owner's answer on custody; G10 slice 3; G8 and G9 when started
---

# The Autopaper object graph: identity, attribution and trust

Standing: undecided | kind: wanted | settled-by: nothing

The owner's words are in
[the direction](../design/owner-direction-autopaper-scale-and-learning-2026-12-08.md).
The audit and plan this file draws on is
[the learning draft](../design/learning-paper-edition-radio-2026-12-08.md),
which is evidence and not authority. The theory is
[the learning engine](../learning-engine.md), which station G7 corrects.

**Which file this is.** This file keeps the name and the stations of the
earlier "learning and trust" mission (K8) and becomes the graph mission,
because most of its stations are already about the graph (attribution,
do-say, the front's score, the root's forecasts) and the owner's words of
2026-12-08 night say the learning is graph learning. The earlier "Autopaper
at scale" file (K7) becomes the
[newsroom mission](choir-autopaper-at-scale-2026-12-08.md): the paper's own
exhaust, several paper computers as clients of the graph, and scale last.

## What moved

Old ids are the two files as drafted earlier on 2026-12-08. T1, R1, E1, P1
to P4, M1 and C1 were this file's; R1, W1, W2, P1, G1, X0, X1, F1 and I1
were the newsroom file's.

| Was | Now | Note |
| --- | --- | --- |
| learning T1 | G7 | the same station |
| learning R1 (radio desk trust) | G8 | stays here: the radio desk is a reader of trust. Not lost |
| learning E1 (edition) | G9 | stays here for the same reason. Not lost |
| learning P1 (attribution) | G2 | the same station |
| learning P2 (do-say) | G3 | now also depends on G1: corroboration is counted over graph events |
| learning P3 | G4 | the same station |
| learning P4 | G5 | adds the nowcast |
| learning M1 (message kinds) | G10 | stays here with T1 (G7) it depends on. Not lost |
| learning C1 | G6 | the same station |
| (new) | G1 | event and story identity in the graph |
| learning D1 to D6 | GD1 to GD6 | the same decisions |
| at-scale D7 (custodian of merges) | GD7 | moved; the default is changed to follow the owner's words, the draft's default is kept in the text |
| at-scale D10 (scorecard) | GD8 | moved |
| at-scale D12 (the root) | GD9 | moved; the same question as GD4 and both kept |
| at-scale rulings: root Texture question | owner_rulings here | moved |
| at-scale D1 to D6, D8, D9, D11 | the newsroom file's ND1 to ND9 | see there |

## What is learned

Trust, as a do-say score: for any actor, how far what it says matches what
then happens. For the paper the actors are sources, entities and claims and
the teacher is the corpus. For the edition the actor is the forecast per
story and the teacher is what the listener plays. For the radio desk the
actors are the DJ, a lesson line and a take's publisher, and the teacher is
the listener's act.

## Identity comes first

Whether two reports are one event is the most basic fact of the graph, and
today it is decided inside each computer: the event id hashes the computer's
id with the opening capture's. With one paper that is harmless. With two,
one occurrence becomes two events with one origin each, so corroboration (two
distinct origins) is undercounted, and the candidate queries are scoped to
one computer, so each computer's management is never offered the other's
stories and duplicate stories follow. The owner's words say this is a graph
concern. Station G1 therefore comes before a second paper computer
(newsroom station N7) and before the do-say score (G3). The design in G1 is
an investigator's proposal read at origin/main f5621382c; it is reviewed
before it is built.

## Order and what runs in parallel

- **Now, in parallel:** G1 (readings and design review first), G2, G7, G8,
  G9. E1's page logic (G9) is Exact and its native builds stay with the lead
  under the one build lock.
- **Then:** G3 after G1 and G2; G4 after G3; G5 after G4 and after the
  newsroom mission's N5 (a cross-file dependency, listed in depends_on) has
  answered what the root is across computers; G10 after G7.
- **Later, named:** G6 (claims and entity do-say in shadow) after G3.

Where this mission stands against the owner's order of 2026-12-08 night:
the prerequisites (the newsroom's N1 to N3) are in motion; this mission is
the second step; tokens and sources are the newsroom's last stations.

## The front page

The owner corrected the lead on this and the correction is a boundary: the
front is a commitment to carry what is heard around the world, a key event
is one many sources carry, and agreement with them is the goal. The score
is coverage, rank and lead time, tracked over time. Sources per event is
reported beside it so that a thin corpus is seen as thin.

Effort, in agent-hours, from the draft and not measured: G7 3 to 5; G8 12
to 16; G9 14 to 20; G2 to G4 40 to 55 together; G5 unknown until the root's
design is accepted; G10 30 to 42; G1 unknown until its readings and design
review are done.
