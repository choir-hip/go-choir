---
definition_version: 7
readiness: drafted
authority: 'the owner, 2026-12-08 (docs/design/owner-direction-autopaper-scale-and-learning-2026-12-08.md): "every message must be a learning signal"; "the paper itself needs an upgrade on its learning process... do we have docs for a plan for this? and user edition and autoradio desk learning needs to improve as well"; "for the paper, the goal is to learn do-say scores for entities and sources. thats basically the ''trust'' which gets learned for everything. indeed, the point is to learn trust. thats 4 stroke learning theory".'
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
    - Of 21 kinds of message between desks, none passes all four checks (it carries a forecast; another party settles it; the result returns to the sender; it moves trust) and three pass three. Ask, Escalate, Feed, Decline, Report, lease requests and the install review are stated and never scored; Cast hypotheses, management's round predictions and /api/precommit are settled by the recipient or the caller; the guard against self-settlement reads a field with no writer.
    - 'Radio desk: one p_heard per segment, settled only by the listener''s end-of-segment act; lessons cite two settled claims and live in the notebook. A replayed skip stays false, nothing calls the take outcome, and nothing is forecast on the device. Whether lessons help has never been measured (ledger claim C120, open).'
    - 'Edition: the edition text sent to the DJ is hard-coded empty; candidates are the paper''s first 40 in the paper''s order; a story the phone places itself carries no forecast, so playing it teaches nothing.'
    - 'Paper: a capture records the feed it came through and the item''s address; its outlet is the domain of that address. Nothing records ''came through X, said by Y''. The graph has no claim node and no edge that says who said what. At least 10 of 253 sources are aggregators by name; 73 Telegram channels and 27 social accounts often relay (an estimate). The source table has no field for it.'
    - 'Paper: importance is one model''s 1 to 10 against a rubric, checked by nothing, and its rows are deleted after 14 days. Each change of the first page is recorded, so the front''s history can be scored. The root Texture is built, off by default, sent back six times, and predicts nothing.'
    - A say-do design of 2026-10-14 exists (docs/reports/claims-events-entities-ontology-2026-10-14.md) that no current document cites; only an offline lab was built from it.
    - 'Unknown: whether a real listener has settled any forecast and whether the notebook is deployed (the docs disagree; no ledger was read); how many independent sources carry an event today, and so whether 253 sources give enough breadth to settle anything (one reading: about half of publish holds were for fewer than two outlets); how many aggregator items already resolve to the original publisher''s address; whether the paper''s desks have enough settlements for the trust view to move anything. The audit''s line numbers came from search agents; ten were re-read by hand and held.'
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
  deliver: 'Everything a desk, a source or a publisher says is scored against what then happens by someone else, the score is readable by whoever it is about, and it decides what they are given next: on the radio desk, in the listener''s edition, and in the paper.'
  artifact: 'on main and deployed: a corrected docs/learning-engine.md; a trust stroke on the radio desk and a wired take outcome; an edition in which every story played settles a forecast; relayed_by and published_by edges on every new capture; a do-say table for original publishers settled by corroboration counted in host code, with a read route; the front page scored on the same table; the paper''s root forecasting what comes next; and every message kind passing the four checks or carrying no number.'
  acceptance:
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
  rollback: 'each station is its own landing and reverts alone. Attribution edges, do-say rows and settlements are append-only and exempt from retention: a revert stops writing them and deletes none. A retired lesson line is restored by the listener in the notebook. The root''s forecasts change nothing a reader sees until a later mission lets the scores steer the front.'
  landing:
    required: true
    environment: staging
    required_receipts:
      - pushed_commit
      - ci
      - deploy
      - deployed_acceptance
value:
  better_means: the share of what is said in the system (by a desk, a source, a publisher, the DJ) that is later met by an outcome its speaker could not write, returned to the speaker, and used to decide what they are given next, goes up from none of 21 message kinds and no source at all
  goodharting_would_be: a score for a relay and not for who said it; reliable scores for sources that only say safe things; corroboration counted from copies of one origin; n too small shown as a number; settlements written by a desk or a model and not by host code; a forecast added to a message that nothing can settle; a front-page score that rewards being different, or one tuned until the paper looks good; a trust stroke that changes a number nobody reads; the learning-engine page corrected and the code left as it is
homotopy:
  realism_axis: 'how slow and how hard to flatter the teacher is: a listener''s act in seconds; what a listener plays over a session; independent publishers over hours; the corpus settling a forecast of tomorrow. And how many actors: a handful of sources before all 253, sources before entities, internal scores before any shown to readers'
boundaries:
  mutation_class: red for code (the object graph's kinds and edges, tape and evidence, the desk protocol, the capture path's one model call); green for station T1; no black act is planned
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
    - no term in the front page's score penalises agreement with what many sources carried (owner, 2026-12-08)
    - listening never reaches the paper unless the person publishes
    - attribution, scores and settlements are append-only, carry when it was true and when it was recorded, and are exempt from retention
    - no named person is scored in public; no score is shown to readers in this mission
    - 'no new model call per capture: extraction rides the capture batch''s existing call, and a quote that does not match the capture is dropped'
  excluded:
    - 'claim nodes and entity do-say beyond shadow; scores read by story writing, source choice or the front''s order: the next mission, named'
    - 'reference outlets'' homepages captured with their rank; forecasts on the device for signed-out listening: later, named'
    - importance and coverage as outcome questions (docs/learning-engine.md, section 10)
    - the mailbox between computers (docs/definitions/choir-autopaper-at-scale-2026-12-08.md, station X1), which applies the same settler rule across computers
  protected_surfaces:
    - 'the Autopaper object graph: its registry of kinds and edges'
    - the capture path and the corpus service
    - the desk protocol lock and the reducer that applies records
    - the tape and the commitment records on it
    - the Autoradio settle route, the notebook and the take outcome
    - the phone app's shared Exact code for the edition
stations:
  - id: T1
    name: the learning-engine page, corrected
    scope: docs/learning-engine.md gains do-say in the owner's words of 2026-12-08, attribution as structure, and the rule that every message is a learning signal with its four checks; sections 8 and 9 are rewritten from the audit, each line re-read in code before it is written, with the date of the reading
    class: green
    review: none
    depends_on: []
    carrier: none yet
    status: pending
  - id: R1
    name: the radio desk's trust stroke
    scope: a lesson line whose forecasts do worse than the rest is retired by rule and one that holds is offered for promotion; the take outcome is called, so a publisher's record fills; a replayed skip re-settles; claim C120 is settled from the proof
    class: red
    review: two seats
    depends_on: []
    carrier: none yet
    status: pending
  - id: E1
    name: 'the edition: every story played is a settled forecast'
    scope: a story the phone places itself gets a baseline forecast (that topic's heard rate) on the person's computer, settled by the same act as the DJ's; the notebook shows each ask with its record; candidates are ordered by it. The page logic is Exact; the forecast and settlement are on the person's computer
    class: red
    review: two seats
    depends_on: []
    carrier: none yet
    status: pending
  - id: P1
    name: attribution as edges of the object graph
    scope: relayed_by and published_by on every new capture, written by host code in the corpus service; extraction of the original publisher from an aggregator's or a relay's item inside the capture batch's existing call; a source row says whether it is a relay; old captures are not backfilled
    class: red
    review: two seats
    depends_on: []
    carrier: none yet
    status: pending
  - id: P2
    name: do-say for a handful of sources
    scope: 'say: a capture''s report that an event happened. Do: at least N other original publishers carry it within H hours, counted in host code, each origin once. A table of say, outcome and evidence captures, bi-temporal and kept; a read route with n, an interval and ''n too small'' where it is; for at least five original publishers'
    class: red
    review: two seats
    depends_on:
      - P1
    carrier: none yet
    status: pending
  - id: P3
    name: the front page on the same table
    scope: 'for each key event (one many original publishers carry): did the paper''s front carry it, at what rank, how early; sources per event reported beside it. The front is a filter on the corpus and is scored as every source is. No term penalises agreement'
    class: red
    review: two seats
    depends_on:
      - P2
    carrier: none yet
    status: pending
  - id: P4
    name: the root forecasts what comes next
    scope: the paper's root Texture states forecasts of which events will be carried by many sources and how prominently, as precommitment records that host code settles from the P2 table; it is custodian of those forecasts and of nothing else, and sees totals, not captures. It follows the answer the Autopaper at scale mission's design gives to what the root is across computers
    class: red
    review: two seats
    depends_on:
      - P3
    carrier: none yet
    status: pending
  - id: M1
    name: every message kind passes the four checks
    scope: 'one rule applied to all 21 kinds: a message names its settler when sent, the settler is host code or a third party, the score comes back at the sender''s next decision, and a message with no possible settler carries no number. Ask, Escalate, Feed, Decline, Report and lease requests get named settlers; recipients and callers stop settling; the self-settlement guard reads a field that is written; a test enumerates the kinds'
    class: red (the desk protocol)
    review: two seats
    depends_on:
      - T1
    carrier: none yet
    status: pending
  - id: C1
    name: claims and entity do-say in shadow (later)
    scope: claim nodes (who said what, with the verbatim span) and do-say for entities, settled from later captures and marked not observable where the actor is not covered; internal only. Named so it is not lost; authored when P2 is proved
    class: red
    review: two seats
    depends_on:
      - P2
    carrier: none yet
    status: pending
decisions_for_the_owner:
  - id: D1
    question: What is the paper's first 'say'?
    why: It decides what is scored first and how soon a score means anything.
    options: a source's report that an event happened, settled by independent corroboration; an entity's dated commitment, settled by what it then does
    default: a source's report settled by corroboration; entity commitments second, in shadow (the draft's default)
  - id: D2
    question: Are named people scored?
    why: A wrong score about a person is a harm a correction does not undo.
    options: sources and organisations only, internal; people in public roles too, under the October design's bar (verbatim quote, readings shown, right of reply)
    default: sources and organisations first, internal only; people later and under that bar (the draft's default)
  - id: D3
    question: Who is custodian of attribution and scores?
    why: One custodian per data kind; whoever writes the score must not be whoever is scored.
    options: the corpus service on the host, append-only; a desk in the paper; the paper's root
    default: the corpus service on the host; append-only; exempt from retention; readable by whoever it is about (the draft's default)
  - id: D4
    question: What is the root across several paper computers, and what happens to the root-desk code that is off today?
    why: P4 builds on the answer; the old code was sent back six times.
    options: the same thing at each level, replacing the old code; revive the old root desk; no root
    default: the same thing at each level; the old root-desk code is left as it is until the new root replaces it, then deleted (the draft's default; the Autopaper at scale mission's D12)
  - id: D5
    question: Does listening ever reach the paper?
    why: A listener's acts are the best teacher there is and are theirs.
    options: no; in aggregate; yes
    default: 'no: the paper''s teacher is the corpus, and listening stays on the person''s computer unless they publish (the draft''s default)'
  - id: D6
    question: How many independent original publishers, within how many hours, settle a report as corroborated?
    why: Too few and a relay's echo passes; too many and 253 sources settle nothing.
    options: set from a first count of sources per event; fixed now
    default: N = 2 others within H = 24 hours until the first count of sources per event is read, then set once from it; both numbers are shown beside every score
owner_rulings:
  - 'on': '2026-12-08'
    decision: every message is a learning signal
    said: the precommitment records protocol is of course correct. philosophically it includes other terms like psa and now 'four stroke learning engine'. every message must be a learning signal
    read_as: 'station M1: a message carries a forecast someone else settles, or carries no number'
  - 'on': '2026-12-08'
    decision: the paper, the edition and the radio desk each need a learning plan
    said: the paper itself needs an upgrade on its learning process... do we have docs for a plan for this? and user edition and autoradio desk learning needs to improve as well
    read_as: this mission; the audit found no current plan for the paper and none for the edition
  - 'on': '2026-12-08'
    decision: trust is the do-say score
    said: for the paper, the goal is to learn do-say scores for entities and sources. thats basically the 'trust' which gets learned for everything. indeed, the point is to learn trust. thats 4 stroke learning theory
    read_as: the product of the paper's learning is a do-say score on each source and entity; the same holds for a desk, a publisher, another computer. Sources come first here and entities in shadow (decision D1).
  - 'on': '2026-12-08'
    decision: the root predicts what comes next
    said: likewise, we should learn to predict what news is coming next, which stories will be prominent. this type of stuff is owned by the autopaper root texture, right? well, what does root texture mean with multiple autopaper vms?
    read_as: station P4; the question of the root across computers is the owner's and is answered by a design (decision D4)
  - 'on': '2026-12-08'
    decision: the corpus scores prominence
    said: the paper chooses the front page, but not randomly. we must beat the market for news front pages. and that means tracking the worlds events. so we can absolutely use the corpus ('the front page' is a filter on the corpus) to score prominence.
    read_as: 'station P3: the paper''s front is scored by the same measure as everyone else''s'
  - 'on': '2026-12-08'
    decision: agreement with many sources is the goal, not a bias
    said: what i mean is, of course we are measuring things over time. the autopaper front page is a commitment to cover the world's key events. the reason its all osint is its all stuff that is common knowledge. if we show wacky or boring stories on the front page why are we even doing it? so, we arent chasing the herd (other sources), we are following what is heard around the world. as we scale up we will be capturing more and more of the osint universe, but the key is that everything has multiple sources covering it
    read_as: 'and: "i think youre trying to solve for a bias which isnt there". Said to correct the lead, who had raised ''chasing the herd'' as a risk. No term in the front''s score penalises agreement; the measures are coverage, rank and lead time.'
  - 'on': '2026-12-08'
    decision: attribution is structure
    said: many of our current sources are themselves aggregators
    read_as: 'and: "indeed, we actually need to do a better job of extracting sources from sources"; when the lead filed that as a later item: "well, it actually isnt. its key for attribution and trust learning"; "and for structuring the object graph". Station P1 is first among the paper''s stations and writes edges of the Autopaper object graph, not a side table.'
now:
  status: working
  slice: none in motion; T1, R1, E1 and P1 have no dependency and may start in parallel lanes
  source_ref: origin/main ae96e596f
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
    claim: 'independent corroboration counted in host code is a fair teacher for a source''s do-say: with 253 sources it settles enough reports that at least five original publishers get a score with n of 30 or more whose intervals separate some of them, and a person reading 30 settlements agrees with 24'
    test: the do-say route on staging after P2 has run for the time it takes five publishers to reach n of 30, and the hand sample
    edge: independence
    delta_o: count corroborating captures by their published_by edge and read a hand sample of 30 chains, since sources that look independent may be relays of one origin and would then confirm each other falsely
    scope_if_supported: reports that an event happened, by sources the paper captures, at today's breadth; says nothing about entities, about claims of fact other than occurrence, or about sources nobody else covers
    status: proposed
    evidence_refs: []
  decision:
    what: 'fastest teacher first: the radio desk, the edition, then the paper with attribution before any score'
    kind: architecture
    status: proposal
    evidence_ref: docs/design/learning-paper-edition-radio-2026-12-08.md, section 4
    owner_ratification_ref: the owner's words of 2026-12-08 cover do-say as trust, attribution as structure, the corpus as the scorer of prominence and no penalty on agreement; the order of stations and every default in decisions_for_the_owner are the lead's and unratified
  belief:
    believed_state: the radio desk runs three strokes; the paper and the edition run none that the world or a listener settles; no message kind passes all four checks; the theory page is stale in two sections and lacks do-say; no code for any station here exists
    main_uncertainty: whether enough events are carried by two or more independent original publishers among 253 sources for corroboration to settle anything
    next_observation: a count on the host of original publishers per event over one week, once P1's edges exist; before that, the share of aggregator items whose link already resolves to the original publisher
  blocker_or_risk: the audit behind the start receipt was read, not run, and most of its line numbers came from search agents
  next_action: start T1, re-reading each line of sections 8 and 9 in code; in parallel write the failure lists for R1 and P1
---

# Learning and trust: every message a learning signal

Standing: undecided | kind: wanted | settled-by: nothing

The owner's words are in
[the direction](../design/owner-direction-autopaper-scale-and-learning-2026-12-08.md).
The audit and plan this file draws on is
[the learning draft](../design/learning-paper-edition-radio-2026-12-08.md),
which is evidence and not authority. The theory is
[the learning engine](../learning-engine.md), which station T1 corrects.

## What is learned

Trust, as a do-say score: for any actor, how far what it says matches what
then happens. For the paper the actors are sources and entities and the
teacher is the corpus. For the edition the actor is the forecast per story
and the teacher is what the listener plays. For the radio desk the actors
are the DJ, a lesson line and a take's publisher, and the teacher is the
listener's act.

## Order and what runs in parallel

- **Now, in parallel:** T1, R1, E1, P1. E1's page logic is Exact and its
  native builds stay with the lead under the one build lock.
- **Then:** M1 after T1; P2 after P1; P3 after P2; P4 after P3 and after
  [Autopaper at scale](choir-autopaper-at-scale-2026-12-08.md) has answered
  what the root is across computers.
- **Later, named:** C1 (claims and entity do-say in shadow) after P2.

## The front page

The owner corrected the lead on this and the correction is a boundary: the
front is a commitment to carry what is heard around the world, a key event
is one many sources carry, and agreement with them is the goal. The score
is coverage, rank and lead time, tracked over time. Sources per event is
reported beside it so that a thin corpus is seen as thin.

Effort, in agent-hours, from the draft and not measured: T1 3 to 5; R1 12
to 16; E1 14 to 20; P1 to P3 40 to 55 together; P4 unknown until the root's
design is accepted; M1 30 to 42.
