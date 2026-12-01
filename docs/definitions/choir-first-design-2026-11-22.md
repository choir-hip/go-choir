---
definition_version: 7
readiness: reviewed
authority: 'the owner, 2026-11-22 about 04:50Z, on draft 2 of docs/design/first-design-2026-11-22.md read back from the top: "great, this is the plan for the next throughline". Earlier the same day: "we are approaching a fundamental redesign. not a refactor but a redesign... in some ways, this is the first design"; "we need to make this efficient and fast".'
review:
  reviewer: none (the owner's statement is the authority for the plan; each station names its own review tier, and the design gets a panel before any red station starts)
  frozen_ref: none
  verdict: none
start:
  captured_at: 2026-11-22T05:00Z
  source:
    canonical_ref: origin/main 080d40510 (docs); the last code commit is 92f068980
    deploy_identity: staging and the paper run 92f068980 (the main-point judgment, deployed 2026-11-21T23:58Z, and read-first, live from about 2026-11-22T01:30Z). The health route does not print the commit; identity is read from the CI run's deploy job and the paper's console lines.
  what_is_true_now:
  - 'Three mechanisms ask which thing a capture belongs to: the intake label (intake_labels.go), the event layer''s call a minute later (event_layer.go), and a management session for up to 12 captures (management_tasks.go). The third ignores the second. Event memberships are read only by the owner''s event view and research''s corpus search.'
  - About 1,000 model calls an hour for about 100 captures judged on the paper (gateway totals, 2026-11-22 02:09Z to 03:09Z). The split by desk is not logged.
  - 'Subjects do not exist. What exists: 6,690 story entity rows with mentions_entity edges and a learned alias lexicon, of which a hand read found 29% are not entities and 24% duplicate another (docs/evidence/entity-layer-baseline-hand-read-2026-11-20.md); captures carry none.'
  - Predictions are stored (CastHypothesis, CalibrationClaim) and scored for some desks; nothing matches an arriving object to an open prediction, nothing settles a prediction when its time passes, and Texture is never shown its score.
  - Sub-calls exist for research only and no run on the paper used one in the 2.5 hours read; the research prompt does not mention them. A child has no tape of its own.
  - The old root desk sits on main behind texture.root_desk (off by default), with an hourly cap, after six reviews without a landing (docs/problems/texture-root-desk-six-reviews-no-landing-2026-11-20.md).
  - A personal edition does not exist as a paper; Autoradio is two server routes and the phone sends the public front page as candidates.
  - After the two search landings the paper sent 47 web searches in the first 2.1 hours of 2026-11-22 (a rate of about 544 a day against 1,865 the day before), from fewer research runs; searches per run did not fall (4.33 against 3.9).
  branches_in_flight:
  - 'lane/graph-first (a4ac4995f at capture): the research digest from the object graph, the graph-first prompt, the refusal gate removed. Both seats sent the first candidate back: research cannot read a Texture document, so the story section was empty in production. Being reworked so the custodian sends the text in its Cast. Belongs to the previous mission and is this mission''s first use of the retrieval shape.'
  - 'lane/exact-train1 and lane/account-partition-s1: the phone cutover and the account boundary; the previous mission''s, untouched by this one.'
finish:
  deliver: 'The paper runs on the desks and engine design (docs/design/desks-and-engine-2026-11-24.md): a capture desk, on the RLM pattern, turns arrivals into a symbolic compression with no agent session spent per capture and is custodian of subjects, mentions and counts; any desk can create another RLM by a protocol act that carries a scored prediction; desks hold the corpus as data in their REPL; management manages scoring and decides no capture; the root steers the page and opens stories; and the management task path, the intake labels and the event layer are deleted.'
  artifact: 'on main and staging: the subject and mention tables with their query verbs; the hot path replacing the intake label''s same-event question, the event layer and per-capture management tasks; predictions that name a subject with matching, settlement and the score shown; stories woken by mentions; the root with stories as sub-calls; the personal root; the Autoradio cell desk; and the deletions listed in the design''s section 9.'
  acceptance:
  - action: a status script reading the gateway journal by desk on the paper, over a whole day
    proves: model calls per capture, per woken story and per published story, by desk; the hot path adds no agent session per capture
    evidence_class: deployed count
  - action: a hand read of 100 capture-to-subject attachments and 50 story pairs the rarity-weighted overlap calls alike, by a reader that did not make the judgment
    proves: attachments are right and likeness finds real duplicates, at bars set in the station before the read
    evidence_class: hand-read sample
  - action: the surprise rate and the prediction scorecard printed by a status script from the paper's records over a week
    proves: predictions are matched, settled on arrival and on expiry, and scored; the share of arriving claims no prediction expected is measured
    evidence_class: deployed count
  - action: the owner reads their own edition and listens to a programme composed from the graph
    proves: the readers work for a person
    evidence_class: owner verdict
  rollback: each station lands as commits that revert; subject and mention tables are derived and are dropped and rebuilt; a retired mechanism is deleted only after its replacement has a deployed proof, in its own commit.
  landing:
    required: true
    environment: staging
    required_receipts:
    - pushed_commit
    - ci
    - deploy
    - environment_identity
    - deployed_acceptance
value:
  better_means: 'three gaps close: the cost of one more capture falls to an embedding and a share of one System 1 call; what the paper holds is found and used before the web (stories cite stories); the paper states what it expects and is measured on what surprises it.'
  goodharting_would_be: a subject table nobody traverses; a surprise rate lowered by predicting vaguely or by subscribing to everything; calls per capture lowered by moving the same sessions to another desk's name; an edition that is the front page with a name on it.
homotopy:
  realism_axis: from stories only (subjects from the rows that exist, predictions that name a story's subject) to captures, then the root, then a person's computer; the same tables, verbs and records at each step.
boundaries:
  mutation_class: red (the tape, the desk protocol, Texture wakes, run acceptance and the registry of kinds are touched); stations 0 and 1 are yellow and orange
  authority_sources:
  - the owner's words of 2026-11-22, quoted in docs/design/first-design-path-2026-11-22.md and in the owner_rulings of docs/definitions/choir-exact-cutover-and-ontology-2026-11-20.md
  - CLAUDE.md (the operating contract) and docs/choir-doctrine.md
  owner_rulings:
  - '"one bucket from which any symbol can be associated with a story... no need to model events and entities as separate things. the real question is about usability, query patterns, efficient traversal" (2026-11-22).'
  - '"we shouldnt need rules. we should be able with prompts to encourage models to search the object graph first, and then the web" (2026-11-22).'
  - '"adding the sources comes later. for now we need to redesign"; "yes, we should codesign the capture path with the sources. that makes sense and gives us a scaling law for our resource consumption and ontology growth" (2026-11-22, evening). Reading: the capture path and the source set are one design. Its output includes a scaling law: for a source of a given kind, language and rate, what it costs per day in disk, model calls and new subjects, measured on the offline slice before it is built, so the number of sources is chosen from the law and not found by running out of disk. Sources of new kinds (a model hub''s listing API, podcasts with transcripts, non-English feeds, forums) are test cases for the design, not additions to the current path. No source is added to the paper before the redesign except by the owner''s own act.'
  - '"we need to redesign the paper at both micro and macro levels, from data architecture to prompt engineering"; "the self-dev part is reminding us not to overfit for text research and writing... autoradio will be a conduit for you to do general computer use. eg you get an important email. autoradio interrupts to read that email aloud, and you respond to it in your voice... or instead of email, its a question from an agent, and the answer influences their next moves which are executed with code" (2026-11-23). Reading: the design builds one general shape (something arrives; what is it about; does it belong to something under way; does it matter now; act; learn) with the paper as its first user, so mail and agent questions use it and do not imitate a news pipeline. "Matters now" must serve interruption as well as story choice.'
  - '"the paper should become, at scale, more economical than exposing raw web search for any agent looking for current events. indeed, ive already been asked to sell it as a data product" (2026-11-23). Reading: this is the design''s measure. For a current-events question, the cost and quality of answering from the paper against answering by raw web search. Our own research desk is the first customer and today it fails the test: 65% of a week''s captures were pages research fetched from the web itself, and giving it the graph first did not cut its web searches (C191 false). Selling it is the owner''s act.'
  - '"the point isnt to cut search to zero, but to cut it down 50, 75, 80, 90 %. and that doesnt even need to cut search volume... it could mean keeping it flat or scaling it while we scale corpus usage even more. weve already cut searches quite a bit, now we need to scale corpus utility" (2026-11-23). Reading: the measure is a share, not a count: of what a run relies on, how much came from the paper and how much from the web, with rungs at 50, 75, 80 and 90%. Web search volume may stay flat or grow. No further work aims at lowering searches per run. Baseline, one window on 2026-11-22: of the pages research read, 27% were held before the run and 35% were new from the web; 238 corpus searches against 188 web searches.'
  - '"we can do learning over retrieval. predictions then retrieval then scoring predictions. and next prediction gets an accumulated sentiment of the past predictions scoring" (2026-11-23). Reading: the learning engine''s four strokes applied to each retrieval: the run forecasts what the paper holds before it asks, the retrieval answers, the forecast is scored by an outcome the run cannot write, and the next forecast is shown the accumulated score. The design panel works out what is forecast, what scores it and how the score is accumulated and shown.'
  - '"key signal is semantic sparsity. whether you are in dense or sparse regions of semantic space. this is what we arent tracking well, and what we should predict. sparse semantic space is novelty" (2026-11-23). Reading: the thing forecast and scored is the density of the corpus around the question or the capture, measured from the vectors the corpus already holds (every capture is embedded). Dense means the paper holds it; sparse means novelty. One measured quantity then serves retrieval (answer from the paper or go to the web), intake (is this new), attention (does it matter now) and the scaling law (does a source land where the corpus is already dense).'
  - '"follow ups to key stories will be important but not sparse. novelty needs to be squared with importance"; "these scheduled jobs are a real hack. thats the stuff that works but doesnt scale... we do need to score captures not stories. indeed, this needs to be a memory-laden accumulating computation. importance is something that you learn continuously. otherwise youre just answering from model priors that were formed before the training data cutoff" (2026-11-23). Reading: importance is a second quantity beside novelty. It is held as accumulated state on the region or subject a capture lands in, updated when a capture arrives (not by a timer), learned from what happened afterwards, and given to any model that judges it. The ten-minute front-importance job (a 1 to 10 opinion of a finished story, with no memory, read only by the front page''s ordering) is what it replaces.'
  - '"so we can count importance of topics, and assign topics to captures. counting importance, that sounds like something that gets done via the root rlm texture. thats how we hold and learn an index over time, in an llms repl" (2026-11-23). Reading: the topic index is held and revised by the root Texture desk as a recursive model with a REPL: the model decides what the topics are and revises them; code it writes does the counting; the index is a Texture, so its history can be read back. Correction, 2026-11-23: the lead first wrote here that the root desk is not on main. It is on main (internal/textureowner/texture_root.go) behind the setting texture.root_desk, off by default, so it runs nowhere unless an owner turns it on. What is parked is the change that removes the setting and runs it on every computer: lane/root-desk-on was sent back by both seats, reworked, and the rework (lane/root-desk-r3, 7a6d66dc4) was never seen passing its whole suites, never reviewed again and never proved on d@e.'
  - 'Lead''s correction, 2026-11-23 01:00Z, after the owner said "we redesigned this already, last night i think": the owner is right. docs/design/first-design-2026-11-22.md (draft 3, read by a panel of five on 2026-11-22) already holds the root (section 4: one long resettable session whose memory is its own Texture, woken by a debounced digest of predictions answered and surprises, stories as its sub-calls), the learning loop (section 6) and the order of work, and its section 9 retires the old root desk, its setting and its hourly cap. So lane/root-desk-r3 is superseded by the design and is not to be unparked. The lead lost this across a context compaction and spent the evening re-deriving it with the owner as if new. What the evening''s rulings above add to draft 3, and nothing else: the measure (the corpus''s share of what a run relies on, beside the surprise rate); semantic sparsity as the signal that is forecast; importance as accumulated state on captures'' regions, which revises "importance is the number of stories about a subject" and answers open question 7; learning over retrieval; the root given aggregates and its index edits as the control on source processing; the capture path codesigned with the sources and a scaling law; the general arrival shape so mail and agent questions are not an afterthought. The next draft is draft 4 of that document with these and with rung 0''s failure (C192), not a new brief.'
  - '"we need to pass the root rlm repl aggregate data about the capture process. and we can look into letting it write code to dynamically change that. eg by adding or deduping/removing subjects, changing topic importance... this is a key parameter for global and user paper/radio usage... and thus tuning source processing" (2026-11-23). Reading: the root is given aggregates of the capture process (not captures one by one) and its edits to the index (add, merge, remove a subject; change a topic''s importance) are the control that tunes the paper, a listener''s own paper and radio, and how hard each source is worked. "Look into" is not yet a decision to let it change the process: each such edit is a recorded act with its reason, reversible, and scored afterwards.'
  - '"the goal of any run shouldnt just be to write the best story, but to be building on and using our corpus, and then the story adds to our corpus" (2026-11-22).'
  - '"we can run captures through vector search, then for each match we can do graph traversal. this is then sampled and provided with metadata and full data accessible in repl" (2026-11-22).'
  - '"stories, textures, should become much more recursive, more frequently citing and transcluding other stories... textures reference textures is the essence of it" (2026-11-22).'
  - 'The root Texture: "giving a global perspective on the paper... each texture agent would be a sub-rlm of the root texture. enabling messaging... it would do much of what management is doing now. and for individual users, it would be similarly tracking a computer-owner model"; "root is one long session. but its repl makes it easily resettable... it writes its own texture, which is a text vector, a list of revisions" (2026-11-22).'
  - '"concurrency is to be achieved by desk subcalls" (2026-11-22).'
  - 'Desks: "yes, the middle form" (one interface a desk, a story addressable inside it, the root observing); the root "should get events. debounced. it can subscribe to events because it makes predictions about events and entities and those predictions register subscriptions"; "stories predict next events and get woken with them. surprises are key" (2026-11-22).'
  - 'Subjects for a capture: "maybe we can predict subjects from keyword extraction and/or vector embedding? and then any prediction can be scored with system1, which can also select subjects from a list, and also suggest more/other/idk which can escalate to llm desk" (2026-11-22).'
  - Autoradio's desk "needs to become a go rlm anyway" (2026-11-22).
  - 'Earlier, in force: "a story stops growing when the main point, the main beat changes"; "revising not making new stories"; no two stories with the same subjects and claims; a subject''s importance is the number of stories about it.'
  - 'Q5, model spend for the offline slice: "yes, i definitely want to spend to make it work... obv" (2026-11-22). Read as: rungs 1 and 2 may spend; no amount was named, so each rung states its estimate before it runs and its measured cost after.'
  - '"unpublished drafts in research are fine" (2026-11-22). Read as: a research run may be given the text of stories not yet published, and its web queries may draw on it.'
  - '"we should design for user computers being always accessible. todays storage issues wont remain" (2026-11-22). Read as: the app gets no separate mode for an unreachable computer; the host''s storage is what is fixed.'
  - 'On Node B''s disk (2026-11-22): "we will offload the tape soon. for now, lets do the other efficiencies"; the only computers to keep are the paper, the owner''s own, and the two test accounts; "we should delete the extra computers. we can make more later"; "Retire it and remove old paper snapshots".'
  - 'On the phone''s sign-in key (2026-11-22), after the lead found Exact keeps secrets in the Keychain itself: "yes, i want to move everything to exact that can be. signing in again is fine." Read as: the key moves to Exact''s secret store; the old native item is deleted, not migrated; this lifts the earlier rule that the owner''s iPhone credential is never moved, for this change only.'
  - decision: the paper's root Texture is the front page and a person's root Texture is their edition
    said: 1) confirmed
    'on': '2026-11-24'
  - decision: subjects, mentions, groups and counts are written by host code acting as a named graph custodian, run as a host service; a story or the root asks for a change by a record
    said: 2) yes, can run this as a host service
    'on': '2026-11-24'
  - decision: new subjects are named by the paper's default model pool, with graceful fallback across the pool
    said: 6) yes, paper default model pool (pool bc we must fallback gracefully here)
    'on': '2026-11-24'
  - decision: nothing goes from a person's computer to the public graph without an explicit act of publishing
    said: 7) nothing, agreed
    'on': '2026-11-24'
  - decision: the offline experiments may spend on model calls
    said: 5) yes, offline may spend on model calls
    'on': '2026-11-24'
  - decision: 'where two designs conflict, the newer one supersedes the older. Order, newest first: the ideal-form draft and design session of 2026-11-23 with the rulings since; the first design, draft 4 (2026-11-22/23); the semantic layer design of 2026-11-20. In particular management does not decide captures in the redesign'
    said: you should think that everything where designs conflict, the new design superceded ... remember, in the redesign management doesnt decide captures. mgmt is currently overloaded and thats the problem
    'on': '2026-11-24'
  - decision: there is one Texture desk; stories are addressable inside it (a story is not its own desk)
    said: 1. one texture desk. stories are addressable
    'on': '2026-11-24'
  - decision: management, beside computer-wide coherence and admitting engineering, also scores some predictions
    said: 2. management also does some scoring of predictions
    'on': '2026-11-24'
  - decision: the root opens stories; a story may open its own successor, provided that cannot run away
    said: 3. yes, the root opens stories... and can stories open successors? good question. id say yes, as long as it doesnt spin out of control
    'on': '2026-11-24'
    reading: 'lead''s reading: a bound on self-opened successors is needed that is a correctness refusal and not a quota on model calls, for example one live successor per story and a successor that draws no arrivals of its own in a day folds back into its predecessor as a section (the ideal-form draft''s rule)'
  - decision: no single capture reaches a desk; host code does arrival, cleaning, copy check, embedding, neighbours, the new-words read, grouping and counting; System 1 or a batched model call takes only the ambiguous remainder; desks see totals and are woken by events
    said: 4. sounds good
    'on': '2026-11-24'
  - decision: '"happening" is the lead''s word, not the owner''s; whether it is a thing apart from a subject is open and is investigated before any design depends on it'
    said: 5. hmm, this question, idk. i never used the word "happening". lets investigate more deeply
    'on': '2026-11-24'
  - decision: importance is a property of subjects; a capture or story with many important subjects is therefore important. Novelty is the other dimension, semantic sparsity, and is not importance. The two multiply
    said: 6. yes, importance is a property of subjects. and captures and stories with many important subjects are therefore important. semantic sparsity is the other dimension. not importance but novelty. these are multiplicative
    'on': '2026-11-24'
  - decision: 'every decision point makes a forecast that is scored; management is responsible for managing scoring: many scores come from objective data, and System 1 models and LLM or RLM desks may also score, which management arranges'
    said: 7. yes, and mgmt is responsible for managing scoring. many scores come from objective data, but we can also use system1 models and llms/rlm desks for scoring, and mgmt handles that
    'on': '2026-11-24'
    reading: 'lead''s reading: management does not decide captures or open stories; it is the scoring authority, so no desk scores its own forecast. Objective settlement stays host code; management chooses and runs the scorer where plain code cannot settle'
  - decision: 'how management scores: with data sources in its own REPL; with System 1 as a tool; in its own thread; by sub-RLM delegation; or by calling other desks'
    said: mgmt can do scoring with data sources in its repl, with system1 as a tool, both in its own thread, or with subrlm delegation, or by calling other desks
    'on': '2026-11-24'
    reading: 'lead''s reading: these are management''s means, chosen per kind of forecast. So that management is not again in the path of every item, scores that plain data settles are settled by host code in bulk and management sees their totals; management spends a thread, a System 1 call, a sub-call or another desk only on what data cannot settle, and on auditing a sample of what it did not look at'
  - decision: 'a capture has many subjects: the aim is a symbolic compression of each capture, not putting captures in buckets. Whether every capture goes through a language model first, in batches, is to be tested as possibly the efficient path'
    said: jensen huang shouldnt be the only subject. captures should have many subjects. basically, we want a symbolic compression of each capture. not bucketing captures. hmm, have to think about this. what about the hybrid path? do we need to pass every story (in batches) through an llm first? maybe thats actually efficient
    'on': '2026-11-24'
    reading: 'lead''s reading: the owner is still thinking, so this is a direction and not a settled design. Experiment E1''s second form used one top subject per arrival, which this corrects. Novelty can then be read symbolically: a symbol, or a pairing of symbols, not seen before among the capture''s subjects'
  - decision: the root wakes on events, never a clock
    said: 8. yes, root wakes on events.
    'on': '2026-11-24'
    reading: 'lead''s reading: the owner did not answer whether a root edit to the index needs a second look; until ruled, each edit is a visible, revertible revision scored as a forecast, with no prior review'
  - decision: a story's point has turned when arrivals on its subjects are novel relative to the story itself, not to the whole corpus (tentative)
    said: 9. i think so
    'on': '2026-11-24'
  - decision: 'research is a service to the root and to stories: graph first, web second, asked for a named gap, reporting what it added and what was missing; it does not open or shape stories'
    said: 10. yes
    'on': '2026-11-24'
  - decision: 'when the listener speaks the local model answers at once and keeps talking until the Autoradio desk interrupts it, and the desk leads off with a transition. Note for later, not now: a separate voice for the local model'
    said: 11. yes, local model answers at once, and keeps talking until interrupted by autoradio desk, which leads off with a transition. we should think about using a separate voice for the local model actually. but save that as a note for later, not now
    'on': '2026-11-24'
  - decision: the personal root learns from everything on the person's computer; that learning is added gradually, and Autoradio comes first
    said: 12. yes, personal root learns from everything. but we can add more learning gradually. autoradio is most important now
    'on': '2026-11-24'
  - decision: 'every model call in the capture path is given a digest of the current paper beside the captures, so the model is up to date: current events, and highly compressed information for the months since the model''s training cutoff'
    said: the model calls need a digest of the current paper in addition to the captures so they are up to date. and not just current events but it should have highly compressed info for the last n months since training data cutoff
    'on': '2026-11-24'
    reading: 'lead''s reading: the digest is one text, the same for every call in a period, so it is a cached prefix and costs little per call. The root is its natural author (its Texture already holds the index, the page plan and the paper''s own numbers), and plain code can render the counted parts. It has two layers: now (the front, the subjects bursting) and since the cutoff (the subjects and turns that mattered, by month, most compressed for the oldest)'
  - decision: the digest goes only to the capture path. Research and the other desks that have a REPL get their context by a different path. Whether the capture path is a single model call that outputs text, a new desk, or research reused, the owner asked and has not ruled
    said: digest only goes to capture path. should be a different context engineering path for  research and other desks which have a repl. the capture path is just a single model call that outputs text, right? or should we make a whole new desk for it? or just reuse research for it?
    'on': '2026-11-24'
    reading: 'lead''s recommendation, not a ruling: a single model call run by the graph custodian host service, no desk and not research, because no capture reaches a desk (ruled) and research has read-only world-evidence authority'
  - decision: 'the capture path becomes a desk eventually, on the RLM pattern: preprocessing first, then captures sent to agents (sub-calls fanned out appropriately) with context engineering that is learned over time. Passing all captures flat into one model call is not the design. This overrides the lead''s recommendation of a single host-run call with no desk'
    said: hmm, i think we will make it a desk eventually. using rlm pattern correctly we should be able to fan out appropriately. just passing in all captures to a model feels wrong to me. we should be able to do some preprocessing and then send them to agents with ongoing learned context engineering
    'on': '2026-11-24'
    reading: 'lead''s reading: the captures are data in the desk''s REPL, not text in its prompt; code groups them (by vector neighbourhood and shared subjects); each group goes to a sub-call with the context chosen for it (the slice of the paper about that group, not one global digest); which context to attach to which kind of group is what is learned, by scoring. The parent never reads a capture, so the earlier ruling that no single capture reaches a desk is read as: no desk session is spent per capture'
  - decision: capture is its own desk, not part of Texture and not research; and if it can be made to work well quickly it is built now, not eventually
    said: well, if we can get it working well quickly, we should make eventually now/sooner. yes, capture would be its own desk. not texture or research
    'on': '2026-11-24'
    reading: 'lead''s reading: the desks are then the root (in the one Texture desk, with addressable stories), capture, research, the Autoradio desk, engineering and management. Capture is custodian of the capture path''s output (each capture''s symbols); the graph custodian host service still writes subjects, mentions and counts from it. Shipping (M7) keeps the landing slot; the capture desk is built beside it in its own lane and lands when it has a reviewed candidate'
  - decision: 'the capture desk owns the graph custodian: it is custodian of subjects, mentions, groups and counts, and the graph custodian is its host service'
    said: '>the capture desk own the graph custodian. yes, record that as a ruling'
    'on': '2026-11-24'
    reading: 'lead''s reading: the root asks for index edits through a record to the capture desk; the root''s own editorial weight on a subject stays the root''s forecast, layered on the counted rate'
  - decision: the shared spacer of 40 sub-call model calls a minute is wrong and is investigated and removed. Any desk can write code that creates another RLM, and the two can send messages to each other over our protocol
    said: 'on rlm: we need to investigate. how did the 40 calls a minute thing get there? thats wrong. and what is the subcall logic? any desk should be able to write code that creates another rlm and both should be able to send messages to each other over our protocol'
    'on': '2026-11-24'
  - decision: batches of twelve captures with a ten-minute deadline are a bad constraint; the capture desk, using the graph custodian, groups and processes, and processes more
    said: 2) groups of 12 captures per 10 minutes is a bad constraint. we need the capture desk using the graph custodian to group and process. we should be processing more. i think we are getting a backlog, no?
    'on': '2026-11-24'
  - decision: the entity candidate service is deprecated with entities and events, and the generic parallel fan-out helper is deprecated in favour of RLM working properly; neither is wired into the capture desk
    said: 3) the entity candidate service... wont that be deprecated as we are moving away from entities and events? and the generic parallel fanout is also to be deprecated in favor of rlm working properly
    'on': '2026-11-24'
  - decision: a desk has the whole corpus and the new captures at its fingertips in its REPL
    said: and youre right about what a capture desk needs. we should definitely be able to have the whole corpus and new captures at a desks fingertips (repl)
    'on': '2026-11-24'
  - decision: creating a new RLM is a delegation act done through the protocol, carrying a prediction of what the new RLM will do, so the prediction can be scored and the system learns
    said: creating a new rlm, a delegation act, should be done via protocol, with a prediction of what that new rlm will do. so the prediction can be scored and we can learn
    'on': '2026-11-24'
  - decision: the corpus in the REPL is for research as well as the capture desk, and is overdue
    said: the corpus in the repl is important for capture desk and research too. im surprised we haven done that yet
    'on': '2026-11-24'
  - decision: some concurrency limits may be required, because providers rate-limit and because of system resource pressure; what they are is learned, not chosen by us in advance
    said: some concurrency limits may be required otherwise we get rate limited by providers. and may cause system resource pressure. but thats something we should learn
    'on': '2026-11-24'
    reading: 'lead''s reading: this fits the delivery rule, which keeps backing off after a provider''s real refusal. A bound on concurrency is allowed when it is derived from observed evidence (a provider''s refusals, measured memory or load) and moves with that evidence, with the evidence logged; a constant picked by us, like the 1.5 second spacer, is not. The fixed spacer is still removed'
  - decision: the lead may take a read-only copy of the paper's database to the iMac to measure the backlog; it may not be duplicated on Node B
    said: 1) yes. you can copy that to the imac. but you cant duplicate it on node-b
    'on': '2026-11-24'
  - decision: a root edit to the subject index needs no second look before it takes effect; it is a visible, revertible revision scored as a forecast
    said: 3) no, default.
    'on': '2026-11-24'
  must_preserve:
  - the paper publishes throughout; a mechanism is retired only after its replacement is proved on staging
  - no switches; no limits on our own model calls; one System 1 call a flush with every question in it
  - one custodian a data kind; desks talk through precommitment records; research has read-only world-evidence authority; a private computer's data never crosses owners
  - a crash restart never resumes work; the root's memory is its Texture, not its session
  - no secrets, tokens or the owner's email in the repo or in output; drills on d@e only; Node B reads are read-only
  excluded:
  - the phone cutover to Exact and the account boundary (the previous mission)
  - any change to search providers, their keys or spending
  - Android
stations:
- id: F0
  name: The desk on every model call
  scope: the gateway's model-call line carries the desk and run; a status script prints calls per capture judged, per story woken and per story published, by desk, for an hour and a day
  class: orange
  review: one seat
  status: pending
- id: F1
  name: Subjects and mentions for stories, and the query patterns tested
  scope: 'read-only first: from the story entity rows and alias lexicon that exist, compute hub sizes and the rarity-weighted overlap of recent story pairs, and hand-read 50 pairs it calls alike. Then the tables (derived, in corpusd''s database), the alias map with a merge as a row, and the five verbs. The design names the custodian before any write lands.'
  class: orange for the read; red for the tables and verbs
  review: one seat; two for the tables and verbs
  depends_on: []
  status: superseded
  note: superseded 2026-11-24 by docs/design/desks-and-engine-2026-11-24.md and stations G1 to G6
- id: F2
  name: The hot path for captures
  scope: candidates by rule (labels and aliases, names and rare phrases, neighbours' subjects); one System 1 call a poll selecting per capture, with other; the escalation desk, many captures a session, and a random share of the unescalated checked; mentions written. Then the intake label's same-event question, the event layer and its store are retired, each after a deployed proof.
  class: red
  review: two seats
  depends_on:
  - F1
  status: superseded
  note: superseded 2026-11-24 by docs/design/desks-and-engine-2026-11-24.md and stations G1 to G6
- id: F3
  name: Predictions that name a subject
  scope: a prediction names a subject and what would answer it; matching at mention write; settlement on arrival (System 1 judges) and on expiry (false); the score shown to the predictor; the surprise flag and rate. Stories only.
  class: red
  review: two seats
  depends_on:
  - F1
  status: superseded
  note: superseded 2026-11-24 by docs/design/desks-and-engine-2026-11-24.md and stations G1 to G6
- id: F4
  name: Stories woken by mentions
  scope: a story's Texture is woken, debounced, by answers and surprises on its subjects, opens with the retrieval shape, cites and transcludes stories; per-capture management tasks and their dispatcher are removed after the deployed proof
  class: red
  review: two seats
  depends_on:
  - F2
  - F3
  status: superseded
  note: superseded 2026-11-24 by docs/design/desks-and-engine-2026-11-24.md and stations G1 to G6
- id: G1
  name: The spacer and the serial switch are removed
  scope: delete the fixed 1.5 s sub-call spacer and the management.serial_tasks setting; one shared back-off per provider route driven by real refusals; a problem record listing every remaining limit on our own calls with what replaces it
  class: red
  review: two seats
  depends_on: []
  lane: lane/spacer-out
  status: working
- id: G2
  name: The corpus in the REPL
  scope: an iterator over captures, a meaning query from code and traversal as values, for research first, with a grant the capture desk can hold unchanged; deletes the generic fan-out helper
  class: red
  review: two seats
  depends_on: []
  lane: lane/corpus-repl
  status: working
- id: G3
  name: Creating an RLM is a protocol act with a prediction
  scope: one creation verb any desk may call; a required forecast, refused when missing; parent and child message each other while running; a child may create a child; a plain model call returning text as a value; sub-call scores shown to the parent before its next delegation; management arranges the scoring
  class: red
  review: two seats
  depends_on:
  - G1
  status: pending
- id: G4
  name: The capture desk in shadow
  scope: host grouping of arrivals, grouped calls with a fixed context recipe returning a symbolic compression of each capture, written beside today's path with a decision-record row per group and nothing a reader sees; the recipe is chosen from the offline model arms (E5)
  class: red
  review: two seats
  depends_on:
  - G2
  status: pending
- id: G5
  name: The capture desk takes over
  scope: the desk on the G3 substrate, custodian of subjects, mentions, groups and counts with the graph custodian as its host service; learned context; management's scoring; cutover; deletion of the management task role, the intake labels, the event layer and the entity candidate service
  class: red
  review: two seats
  depends_on:
  - G3
  - G4
  status: pending
- id: G6
  name: The root as designed
  scope: 'the root inside the one Texture desk on the same substrate: woken by events, steering the page render, asking the capture desk for index edits, opening stories; stories may open successors'
  class: red
  review: two seats
  depends_on:
  - G5
  status: pending
- id: F5
  name: The root
  scope: one long resettable session whose memory is its Texture; woken by its predictions and by surprises; stories as its sub-calls with their own tape; the old root desk, its setting and cap, and the research child spacing are deleted
  class: red
  review: two seats
  depends_on:
  - F4
  status: superseded
  note: superseded 2026-11-24 by G6
- id: F6
  name: The readers
  scope: a person's root and its Texture as their edition, reading the public graph with nothing flowing back; Autoradio as a desk that runs cells and composes by traversal
  class: red
  review: two seats
  depends_on:
  - F5
  status: pending
decisions_for_the_owner: []
now:
  status: checkpoint_incomplete
  closed_on: 2026-12-01
  closed_note: 'G1 (36ef46900) and G2 (f35902963) landed; their claims C244 and C249 are still open in the ledger. G3 to G6 (delegation as a protocol act, the capture desk, the root as designed) are not built and move to the learning-system work in the campaign''s list. Audit: docs/evidence/old-missions-audit-2026-12-01.md. The rest of this card is as it stood before the audit.'
  as_of: 2026-11-24T02:10Z
  slice: G1 (lane/spacer-out) and G2 (lane/corpus-repl) building in parallel; the offline model arms (E5) running; the design is docs/design/desks-and-engine-2026-11-24.md
  source_ref: origin/main at the time of this card
  deploy_identity: staging and the paper on 92f068980
  candidate: none frozen
  conjecture:
    claim: 'the subjects the paper already names for its stories are enough to find its duplicate stories: of the 50 recent story pairs with the highest rarity-weighted shared-subject score, at least 30 are judged the same story or one a part of the other by a reader that did not compute the score'
    test: the F1 read on the paper's data and a hand read of the 50 pairs
    edge: missing_oracle
    edge_note: the entity rows are 29% not entities and 24% duplicated, so overlap may be carried by junk subjects; a high score could also only restate vector nearness
    observer_upgrade: the same 50 pairs scored by vector distance alone, so the read shows what subjects add
    scope_if_supported: build the tables and verbs on this likeness measure (F1's second half)
    ledger_id: C190
    status: supported
  believed_state: 'the owner and the lead worked the design through on 2026-11-24 (about thirty rulings); offline experiments E1 to E4 settled (C215 to C231): importance from subjects holds, every distance-based novelty fails on a turn, no saturation law, a group is not a kind apart from a subject. The code has no RLM that calls itself, no corpus in the REPL, no scored delegation; a spacer outlived its bucket'
  main_uncertainty: what measures novelty; whether grouped calls with context see a turn that flat batches miss (E5 arm E against D)
  next_observation: the E5 report; the builders' reports on G1 and G2; the backlog measurement from a copy of the paper's database
  blocker: none
  next_action: review G1 and G2 with two seats each when reported; start G3; choose G4's context recipe from E5; keep shipping (M7) in the landing slot
operating_notes:
- Roles and review seats are in CLAUDE.md; builders work in lanes (lane new <name> --base origin/main) and compile Go on the build VM.
- A test of anything a desk reads runs with the reader gate in enforce, as production ships (the graph-first digest passed its tests in observe and was empty in production).
- No test touches the Mac's real Keychain.
- A retired mechanism is deleted in its own commit after the replacement's deployed proof; before a deletion, grep docs, specs, skills and code comments for citers (standing question 3).
receipts:
- 'the design: docs/design/first-design-2026-11-22.md; the path to it: docs/design/first-design-path-2026-11-22.md'
- 'the previous goal, still live for the phone cutover and the search landings: docs/definitions/choir-exact-cutover-and-ontology-2026-11-20.md'
---

# The first design: the mission of 2026-11-22

Standing: governing | kind: wanted | settled-by: owner 2026-11-22 ('great, this is the plan for the next throughline'), authority field line 4 | note: desks-and-engine-2026-11-24 wins where they conflict

The owner called the day's design "the plan for the next throughline". The
design is [docs/design/first-design-2026-11-22.md](../design/first-design-2026-11-22.md);
this file is its mission: the start, the finish, the stations and what the
owner still has to decide. The previous mission continues beside it for the
phone and for the search changes already in flight.
