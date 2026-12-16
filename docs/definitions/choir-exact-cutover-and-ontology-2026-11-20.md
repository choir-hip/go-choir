---
definition_version: 7
readiness: reviewed
supersedes: git-history-archive/definitions/choir-exact-search-entities-2026-11-20.md
authority: 'the owner, 2026-11-20 about 22:40Z: "we need to be aggressive with the cutover from Swift to exact, and aggressive with the ontology work for search events and entities, with the right design for the REPL to be queried so that we are more efficiently using our external search provider credits. And I think we should write a new throughline goal mission, and then I''ll set thread so that we''re using it."'
review:
  reviewer: none (the owner's statement is the authority; each station names its own review tier)
  frozen_ref: none
  verdict: none
start:
  captured_at: 2026-11-20T22:42Z
  source:
    canonical_ref: origin/main 79dbca58d (docs); the last code commit is bfc1492c6
    deploy_identity: staging runs bfc1492c6 (deployed 16:27Z; the owner's screenshot of the phone's About page showed phone and server both at bfc1492c6). The health route does not print the commit; unknown from it.
  what_is_true_now:
  - 'Exact: non-voice native code on main is 95 files, 18,366 lines, 93 interface names (scripts/autoradio-native-ceiling.txt); it was 119 files, 28,093 lines, 145 names when the measure began on 2026-11-19. Landed in shared code: sign-in, sync, mail, files, podcasts, the Textures list, conversation rows, themes, About; demo mode deleted. Android has no sign-in, audio or voice; the Mac app is not started.'
  - 'Why the cutover stalled (the lead''s reading, 2026-11-20): each page was ported with a carry-over of the Swift build''s stored data, and review sent each back two to four times over the carry-over; and moves ran one or two at a time. Both are now changed by owner ruling (no carry-over) and by running moves in parallel.'
  - 'Search: 3,058 web searches sent by 22:31Z, about 3,260 for the day against the target of 1,000; all Keenable. The need-test holds refuse 30 to 40% of attempts. 90% of research runs are a story''s first run and carry 94% of searches (docs/evidence/research-runs-with-nothing-new-2026-11-20.md). About 800 stories and 5,000 captures a day (assumed from the design brief, not re-read).'
  - 'The semantic layer as built (docs/evidence/semantic-layer-as-built-2026-11-20.md): one registry of 109 object kinds and 86 edge kinds with custodians; facts about the world in at least ten homes and six shapes; events on the paper computer''s own store with no edge to stories, captures or entities in the Autopaper object graph (282 of the 300 newest events have one member; 84% of questions minted an event, 2.8% joined); entity identity is a hash of the normalised name (4 of 6,995 with a Wikidata id; 29% of 200 sampled attachments not entities; nothing merges); a story has four id forms that do not join; an outlet is a string; a research cell has no verb that reads an entity, an event by id, an outlet or an edge. The entity attach path is gated by the setting research.related_story, a switch; whether it is on for the paper is unknown.'
  - 'Design in flight: an Opus pass is writing docs/design/semantic-layer-2026-11-20.md from the ground up under the owner''s brief (stories with a semantic representation; identity as recorded, reversible judgments by vectors, System 1 and RLM agents; a typed Go library in the cell; the consolidation mechanism). Not returned at capture time; nothing red is built on it before the owner has read its opening page.'
  - 'Duplicate stories: a measurement is running (docs/evidence/duplicate-stories-on-the-paper-2026-11-20.md, not yet written). The owner''s hypothesis: overlapping stories on one topic lower the paper''s quality and spend searches.'
  - 'Publishing defects found today, not fixed: twelve stories have not published since 2026-11-08 because their disclosure labels only grow (docs/problems/disclosure-gate-refuses-story-publishes-on-the-paper-2026-11-20.md; the fix is at the label carry, red); 10 to 48 story publishes an hour have failed since at least 2026-11-18 with "502 failed to load private texture revision": the guests revision read passes the proxys 30-second timeout because it scans the whole scopes entities per revision, and a failed publish is not retried (docs/problems/story-publishes-fail-loading-the-private-revision-2026-11-20.md); management replies with no objective wake research desks (docs/problems/research-desks-woken-by-management-replies-loop-2026-11-20.md).'
  - 'Host: Node B 122 GiB free; each paper snapshot needs about 50 GiB for under two hours and took 73 minutes of a 90-minute budget at 18:07Z.'
  branches_in_flight:
  - 'lane/exact-edition-picks 80740057d: sent back twice; being rebuilt with no carry-over (picks start empty; the old file is left unread). One review follows.'
  - 'lane/exact-takes c534f89c0: sent back four times; being rebuilt with no carry-over at all. One review follows.'
  - 'lane/exact-about-build-row 9c8555f7e: the About page''s Build row shows the commit and time (the owner: "We should put the actual build in the phone rather than build one"; the lead''s reading, unconfirmed). Simulator proof running, seat 2 review running.'
  - 'lane/exact-reader, lane/exact-bar-runsheet, lane/exact-mail-files-rest: three builders started 22:35Z; no commit yet. Each lands in slices.'
  - 'lane/search-leads-l2 1e925aa37: the corpus says how strong and recent its best answer is, as a log line with no behaviour change; first review sent it back, repair pushed, the whole suite was running on the build machine; needs re-review and the security trailers.'
  - 'lane/reply-wake-fix 1a8f60f75: a management reply with no objective does not wake a research desk; sent back by the lead to keep waking a desk that is waiting on an Ask; unreviewed.'
  - 'lane/story-events-e5 (no pushed commit): a published story carries its event ids. Red. Not to land until the design confirms its shape.'
  - 'Stopped for the owner, kept: root-desk-r3 7a6d66dc4; snapshot-stream 0873aa1fc; exact-convo-edit 4b58dba83 (the Texture editor); owner-act-enforce ba32aa571; dispatch-deadlines 04a06df51 (failing suite). lane/search-ceramic ad404a072 is kept by the owner''s word.'
finish:
  deliver: 'Everything in Autoradio outside voice is shared Exact code, and the paper knows what it already holds: every story, capture, event, entity and outlet is an object in one identity space that an agent can query from its cell, so the paper builds one deep, growing narrative for each topic that takes in every development as it arrives, where a newspaper would print a new article for each beat, and the web is searched only for what is new.'
  artifact: 'on main and staging: (X) each remaining page''s logic in mobile/AutoradioLab with its Swift deleted and the native ceiling lowered; (O) the unified semantic layer of docs/design/semantic-layer-2026-11-20.md landed station by station, with the typed cell library; (C) story consolidation running on the paper; (P) the publishing defects fixed. On the owner''s phone: a build of main after each group of page moves.'
  acceptance:
  - action: scripts/check-autoradio-native-boundary on main, reported at every hourly tick
    proves: non-voice native files, lines and names; the count only falls from 95 files, 18,366 lines, 93 names; the finish is only what voice and the platform force, each with its reason beside the call
    evidence_class: gate output
  - action: mobile/scripts/proof-real.sh on the lead's simulator against staging as d@e, screenshots read by the lead, for each moved page
    proves: the page shows real data from shared code
    evidence_class: rerunnable script output plus the screenshots
  - action: the owner's own words after opening a phone build
    proves: the app works for its owner; nothing else proves it
    evidence_class: owner verdict
  - action: the ten agent questions of the design, each run as Go in a research cell on d@e against staging, output kept in docs/evidence
    proves: an agent can read events, entities, claims, outlets and edges with vectors in the same call, with ids that join
    evidence_class: deployed proof, rerunnable
  - action: a hand read by someone other than the writer of 100 event joins and 100 entity attachments made after the layer lands, against the baselines (events 282 of 300 singletons; entities 29% not entities, 23.9% with a second id)
    proves: identity judgments are better than a name hash and a mint per question, or they are not
    evidence_class: production sample recorded in docs/evidence
  - action: scripts/status-hourly search usage block and --history over a full UTC day, with distinct happenings published that day and stories with a second outlet
    proves: web searches under 1,000 a day with coverage not lower; a count that falls because research stopped is a failure
    evidence_class: production journal counts
  - action: the duplicate-story measure rerun after consolidation lands
    proves: the share of new stories that duplicate a happening already covered has fallen against the first measurement
    evidence_class: production counts and a hand read
  rollback: each landing reverts as one commit. Derived tables and vectors are dropped and rebuilt. Identity judgments are records, so a merge or a retirement is undone by a superseding record, not by a revert. The phone rolls back by installing the previous build of main.
  landing:
    required: true
    environment: staging
    required_receipts:
    - pushed_commit
    - ci
    - deploy
    - environment_identity
    - deployed_acceptance
    - device_install
value:
  better_means: 'three gaps close: non-voice native lines fall to what voice and the platform force; a happening on the paper has one story, linked to its events, entities and sources in one graph an agent can query; web searches a day fall under 1,000 because the paper can tell what is new.'
  goodharting_would_be: Swift moved behind a thin native wrapper, or a page moved with its tests deleted; a typed library nobody's cell calls; entities and events counted as linked while judgments are still a hash and a mint; consolidation that lowers the story count by dropping coverage, or one story that swallows unrelated happenings and reads as a list; a search count that falls because fewer runs start; a design document counted as the layer.
homotopy:
  realism_axis: from one page slice proved on the simulator, to no page logic in Swift and the owner's phone; from the library answering on d@e, to the paper's research desks using it in their runs; from an hour's search count after a deploy, to a full UTC day.
boundaries:
  mutation_class: red (the semantic layer touches the tape, export, the registry and the desk protocol; page moves are orange, red where they post server ops)
  authority_sources:
  - CLAUDE.md (binding)
  - docs/choir-doctrine.md, docs/learning-engine.md, docs/computer-ontology.md
  - docs/evidence/semantic-layer-as-built-2026-11-20.md (ground truth for what exists)
  - docs/design/semantic-layer-2026-11-20.md (once written and read by the owner; until then no red station of track O or C starts)
  - docs/evidence/semantic-layer-prior-art-2026-11-20.md (failure modes only; its numbers are not facts)
  - docs/problems/autoradio-app-logic-is-swift-not-exact-2026-11-18.md
  owner_rulings:
  - '"keep working to get as much in exact as possible. investigate these borderline cases. they may be doable in exact"; "remotesystem1 and remoteprogamme are both to be deprecated in favor of the autoradio desk working as designed"; "if you find something that you think doesnt work with exact, research exact docs to figure out how to make it work... its a fantastic framework"; on the sign-in key: "yes, i want to move everything to exact that can be. signing in again is fine" (2026-11-22). Reading: a native file stays only with a cited passage of the Exact reference showing shared code cannot do it; BasicStages.swift is split, its two remote clients are deleted once the desk covers them.'
  - '"im thinking about contradictions, like where one says the war is over and another says its still going. basically, what we are calling events are really categories. and entities are actors... if we have trouble articulating the distinction, is it well formed?"; then, on the lead''s proposal of one subject kind with the role on the mention and what is said held as a source''s claim: "yes, this is much better. much simpler. just one bucket from which any symbol can be associated with a story. ahh, it is relaxing to release that type structure. no need to model events and entities as separate things. the real question is about usability, query patterns, efficient traversal" (2026-11-22). Reading: events and entities are not separate kinds; one kind of subject is what any account may mention; this supersedes the same day''s earlier readings that named four objects. The open work is the query patterns and their cost. Recorded in docs/design/first-design-2026-11-22.md.'
  - '"root is one long session. but its repl makes it easily resettable. the point of it being root texture is that it writes its own texture, which is a text vector, a list of revisions. so it always has enough context with its latest version and tools to read prior versions in addition to what events and inbound it receives" (2026-11-22). Reading: the root runs as one long session that can be reset at any time; its memory is its own Texture document and that document''s revisions, not the session.'
  - '"yes, bingo. useful additions. stories predict next events and get woken with them. surprises are key" (2026-11-22, on the lead''s additions to prediction as subscription). Reading: a story''s Texture predicts its own next events and is woken by them as the root is; an event that matches no prediction is delivered as a surprise and its share is measured; a prediction whose time passes is settled false; on a person''s computer the owner''s acts settle the root''s predictions about the owner.'
  - '"hmm.... one endpoint per desk may be wrong."; then, on the lead''s middle form (one interface a desk with many addressees inside; the root observes and does not relay): "yes, the middle form. and the question is how does the root desk get updates ? it should get events. debounced. it can subscribe to events because it makes predictions about events and entities and those predictions register subscriptions... thats how it ought to be" (2026-11-22). Reading: other desks may address a story inside the Texture desk; the root is asked about the whole and sees the rest; the root is woken by a debounced digest of events matched to subscriptions, and a subscription is registered by each prediction the root makes about events and entities. Recorded in docs/design/first-design-2026-11-22.md.'
  - '"graph traversal should make it easier for autoradio desk (which needs to become a go rlm anyway) to compose. but hmm, how does autoradio desk connect to root texture? indeed, i think it shuold connect to root texture, not to individual textures. thats the whole desk pattern, actually, that the desk, regardless of how many agents in it, only has one endpoint to other desks" (2026-11-22). Reading: a desk has one endpoint to other desks whatever runs inside it; the Texture desk''s is the root Texture; the Autoradio desk becomes a desk that runs Go cells and talks to the root Texture only. Recorded in docs/design/first-design-2026-11-22.md.'
  - '"events can span over time and space. locality is a fallacy"; the Iran war "is a story, comprised of entities (which include abstract entities like governments or militaries)"; the blockade of the Strait of Hormuz "is background of many stories. its a story"; "stories, textures, should become much more recursive, more frequently citing and transcluding other stories... the whole point of choir is that we can be self-referential. textures reference textures is the essence of it. and because a texture story encapsulates entities and events, we can traverse the story graph in addition to doing vector semantic similarity operations" (2026-11-22). Reading: the 2026-10-20 ruling that an event is one place and one time no longer holds as written; stories are made of stories as well as of events and entities, and cite and transclude each other; the graph is walked through stories. Recorded in docs/design/first-design-2026-11-22.md.'
  - '"story and event? shouldnt events be different. stories have many events."; "this is one key way how we can compare captures. by the events they cover. we shouldnt have multiple stories with exactly the same events. and the importance of events should match the quantity of stories the event is involved in. stories, events, and entities all have many of each other" (2026-11-22, correcting the lead, who had proposed that a story and an event are one object). Reading: capture, event, entity and story are four objects, many to many; captures are compared by the events they report; two stories with the same event set are one story; an event''s importance is the number of stories it is in. Draft: docs/design/first-design-2026-11-22.md.'
  - '"ahh, ok, we are approaching a fundamental redesign. not a refactor but a redesign... the system works at a prototype level, and this will let us get to production. in some ways, this is the first design. like, every version of autopaper and autoradio up to now was a test to prove it could be done... now weve succeeded. so now its to make it nice"; "the question for root texture, is wouldnt that perhaps make sense with autopaper? giving a global perspective on the paper. and architecturally, the point is that each texture agent would be a sub-rlm of the root texture. enabling messaging. so, the root texture would be in charge of predicting the future of the autopaper. it would do much of what management is doing now. and for individual users, it would be similarly tracking a computer-owner model, and have comms with subtextures"; earlier the same hour: "concurrency is to be achieved by desk subcalls" (2026-11-22, after the trace of how a capture reaches a story: three mechanisms ask which story a capture belongs to, the event layer is written and not read, research sub-calls are used by no run, about ten model calls per capture judged). Reading: a redesign of Autopaper and Autoradio''s server side is wanted and gets its own design and goal file; this mission''s landings continue. Direction given: the root Texture holds the paper''s whole view and its forecasts and takes over much of management''s present work; each story''s Texture runs as a sub-call of the root, which is how they message and how work runs at once; on a person''s computer the root tracks a model of the owner and talks to that computer''s Textures.'
  - '"basically, the goal of any run shouldnt just be to write the best story, but to be building on and using our corpus, and then the story adds to our corpus" (2026-11-22). Reading: every run''s stated objective is to use and build on what the corpus holds and to leave it better; the story is an addition to the corpus. The prompts say so, what a run leaves behind (captures, its report, the gap it found) is surfaced to the next run, and the proof measures how much of a run''s sourcing came from the corpus.'
  - '"hmm, we shouldnt need rules. we should be able with prompts to encourage models to search the object graph first, and then the web. its not that they shouldnt search the web, but that our object graph is better than the web in many ways. we should be able to provide a lot of compressed context from the object graph, from prior stories, more than a web search" (2026-11-22, on the plan to tighten the read-first gate). Reading: the lever on web searches is what a research run is given and told, not what it is refused. A run opens with a large compressed digest from the Autopaper object graph (prior stories and what they hold), more than a web search returns, and the prompt says the graph comes first; the web stays open. The refusal gates on search and the SearchFresh escape are the wrong tool and are removed; the measurements stay.'
  - '"there must be a way to play audio in background with exact. by no means will we have the same functionality in exact and native and switch between them to background the app. again, there must be background audio support. if there isnt, we will add it to exact" (2026-11-22, on the train''s last failing proof check). Reading: the radio''s queue is never handed to a second, native implementation when the app leaves the front; background and locked-screen playback is done through Exact, and where Exact lacks it the support is added to Exact itself, not beside it in the app.'
  - '"hmm, is maybe the design a problem? should we really be going through the account gate so much?"; "we should allow users to be signed in to multiple accounts, as we do on choir.news. but that is a separate thing from signing in and out without disrupting service"; "i never asked for signout without disrupting service" (2026-11-21, on the phone''s account boundary). Reading: the phone holds several signed-in accounts, each in its own partition; a sign-out may stop the app and start it fresh; the wipe-on-change gate that keeps running through a sign-out was built for a requirement the owner never gave, and is replaced. The amendment is a section of docs/design/account-boundary-2026-11-21.md.'
  - '"the more that we send a capture to existing trajectories with accumulated context, the better." (2026-11-21). Reading: a capture goes to a story that exists whenever one fits, and that story''s research starts from what it has already read and holds; the measure is the share of captures sent to an existing trajectory, read from scripts/status-story-choice.'
  - '"you should be far more aggressive. bigger chunks. fewer runs/tests" (2026-11-21, on the cutover). Reading: the package lanes are merged on one integration train with one native build, one simulator proof and one landing; a lane has no proof of its own, and a builder runs its suites once at the end.'
  - '"another thing to optimize searches is we can perhaps do fewer research runs. if we do better at clustering stories, every capture doesnt need to be its own trajectory. indeed, it shouldnt. we should be sending captures to existing trajectories, and clustering overlapping captures in the same trajectory" (2026-11-21). Measured the same day: about 690 research runs a day, and 93% of web searches are sent by a story''s first run. Research runs started per day is a reading of the main-point landing.'
  - '"on search, we should be reading much more and searching less" (2026-11-21), said on seeing that runs read 9% of the pages their searches return and send 44% of later searches with no page read since the last. A run reads what it holds before it searches again.'
  - 'On what stays native: "should all this remain swift? research exact to see which of these could be exact. anything which can, should be. since that facilitates better cross platform. on-device models are more likely to be swift than the audio player or microphone." and "the cutover is essential" (2026-11-21). The lead''s reading: the voice list is not fixed; the audio player, microphone and audio session move to Exact wherever Exact carries them, after the research says which; fixing the audio bugs and setting up newer models are not this mission.'
  - '"whats going on with the exact cutover? its moving super slowly" (2026-11-21). The cutover moves by whole packages of files built in parallel, each deleting its Swift, and is measured in non-voice Swift lines deleted.'
  - '"raw duplicates may be only 17% but we can probably do more story clustering for where they overlap", and the lever chosen for the rest: fewer searches per run (2026-11-21): a research run sends one search and reads what it returned before another; clustering goes past exact duplicates to stories that overlap. Not chosen: waiting before a first search, researching fewer stories, relaxing the 1,000 target.'
  - 'When it is unclear whether a new article has the same main point as a held story: "Lean to revising" (2026-11-21). The lead''s reading: an unclear case is folded into the existing story; a wrong merge must therefore be visible and undoable, which the design has to provide.'
  - 'On staging the ontology over days: "no, it shouldnt take days or weeks to build. you can do this all overnight" (2026-11-21). The main-point judgment and the read before a search are built now, in parallel, on what exists; the wider query library follows them and does not gate them. Red changes still take their two reviews and their deployed proof.'
  - '"I asked for the whole app to be written in exact from the beginning. And then it got written in Swift. And then I keep asking for the cutover, and then it keeps not happening." (2026-11-20)'
  - '"I don''t need to save stuff from the last couple days of testing. The app is very new. We haven''t launched it yet. I don''t need to save anything." (2026-11-20): a moved page carries nothing over from the Swift build and never reads the old native file.'
  - '"Yes, I can pick my edition topics again. That''s fine." (2026-11-20)'
  - '"Yes, takes absolutely belongs in the product, but it''s not a separate feature that you start by clicking a button... the real interface for takes needs to be initiated from voice. But anyway, we can just leave it as it is... I never asked for muting." (2026-11-20): takes stays as it is; the voice-first design and the removal of muting are not in this mission.'
  - '"The reader app. Reads PDFs and ebooks, but they don''t need to be books." (2026-11-20): the words "books" and "shelf" are not the owner''s; the thing is imported documents.'
  - '"Are you saying we still haven''t done events and entities? Let''s do that. I''ve asked for that like 10 times now." (2026-11-20)'
  - '"we need to really architect the events and entities... That every story has a semantic representation, so that we''re building a whole ontology... re-architect it so that it''s all unified rather than ad hoc. make it so that it''s easy for agents in their REPL to query and use it." (2026-11-20)'
  - '"I don''t want to over-index on what the BBC did or what some single study with a 60% number says. We actually need to design this from the ground up, recognizing that we have more advanced agents than anyone has had in the past, right? We''re using RLM. We have a whole ontology built in." and "we do have the System 1 models as a tool as well." (2026-11-20)'
  - '"I think the stories we may be doing duplicate stories of the same topics. So that''s one way that we can improve the quality of the paper by consolidating overlapping stories, and also that''ll end up reducing searches." (2026-11-20)'
  - '"the deduplication stuff should be rewritten later to use the ontology. Since for stories with significant overlap we should be revising not making new stories. This way we will develop fewer deep stories on key topics rather than many shallow stories that cover parts of it. In this way choir.news will be very unlike a newspaper which has a new article for every beat of a story. Choir should instead build a singular narrative that incorporates all the article as they accumulate over time" (2026-11-20): a development is a revision of the story that holds the topic, not a new story; the design''s default of opening a follow-on story after 24 hours is overruled. C1b is a stopgap to be rewritten on the ontology.'
  - '"Ok let''s update to latest exact too"; "I do want to update Exact. We''re going to be writing the latest versions of Exact for some time. We definitely should be on the latest before we write all this exact code." (2026-11-20): the Exact pin moves from de212e671 to upstream FIRST, and is kept current after; X0 is the first station of track X.'
  - '"a story stops growing when the main point, the main beat changes. for example, an election story, before the election, the story could be about momentum or ads or debate or what someone said. These are all different stories. Then election night, the story is the election results as they''re coming in. Then the next day, the story is who won and who lost. Right? So the point is not to put everything in the same story, but that we can use natural reasoning to cluster things so that We aren''t making new stories every time a newspaper has a new story." (2026-11-20): a story is one main point. New material that serves the same main point revises that story; when the main point changes, a new story begins. The boundary is a judgment made by reasoning (an agent or System 1 reading both), not a time window, a vector threshold or a topic label. This answers Q6.'
  - '"For texture, we should be using exact wysiwyg markdown text editor (research it in exact repo) and their pretext/reflow/textflow text calculation stuff" (2026-11-20). What the source says (docs/reference/exact/markdown-editor-and-textflow.md): Pretext is not part of Exact; textflow and the reflow demo are Exact''s text layout for reading; the Markdown editor is the one we already use, WYSIWYG only on the web, with our patch 0001 hiding syntax on iPhone.'
  - '"if you upload a file that''s actually going to your computer... So uploaded files really shouldn''t be deleted because they''re saved in the cloud." (2026-11-20)'
  - '"The point is that we have two goals right now. To finish the cutover to exact... And to finish the search and ontology work, which involves entities and events. Takes and muting is beside the point." (2026-11-20)'
  - '"we should be able to get our searches underneath 1,000 per day... we only need to search for things which are new information for us" (2026-11-19).'
  - '"be sure to use the lander and builder vms on node a. The key constraint is our local cpu usage. Exact builds should be fast though, so the more we port to exact the faster it gets." (2026-11-20)'
  - decision: the paper's snapshot budget stays at 90 minutes
    said: 2) yes,delete tape of deleted computer. otherwise i agree with recommendations
    'on': '2026-11-24'
  - decision: the no-spend and offline experiments run before the semantic layer's design is decided; the lead walks the owner through the semantic layer design once more on the night of 2026-11-24 before the owner sleeps
    said: 8) yes, we can do the experiments first. but i do want you to walk me through the semantic layer design once more before i go to bed (2-4 hours from now)
    'on': '2026-11-24'
  - decision: 'where two designs conflict, the newer one supersedes the older. Order, newest first: the ideal-form draft and design session of 2026-11-23 with the rulings since; the first design, draft 4 (2026-11-22/23); the semantic layer design of 2026-11-20. In particular management does not decide captures in the redesign'
    said: you should think that everything where designs conflict, the new design superceded ... remember, in the redesign management doesnt decide captures. mgmt is currently overloaded and thats the problem
    'on': '2026-11-24'
  - decision: everything that can be converted to Exact is converted, the Swift tests with the logic they test; this is essential, not optional
    said: yes, we need to convert everything to exact that can be converted. im adamant about this. its essential.
    'on': '2026-11-24'
    reading: 'lead''s reading: this includes the conversation logic now in Swift beside the voice (turn policy, the talk state machine, the local acknowledgement, hands-free state, turn context, the programme player), leaving Swift only the audio session, the microphone, speech and the on-device models. Tests are rewritten from the behaviour, failure list first, not translated line by line'
  - decision: mail on the phone is stored without extra encryption; Android encryption needs are dealt with later
    said: 2) yes, accept it. mail without extra encryption is fine. we will deal with android encryption needs later
    'on': '2026-11-24'
  must_preserve:
  - no secrets, tokens or the owner's email in the repo or in output; .env, .env.bak-bedrock-20261109124037 and stash devin-provider-wip hold secrets and are left alone
  - the owner's iPhone credential is never changed, moved or re-keyed
  - nothing changes on the paper or other users' computers except by deploy; drills run on d@e only; Node B reads are read-only
  - no switches; no limits on our own model calls; one Jev call per flush with every question in it; a web search fix is the caller fixed, never a cap
  - one custodian per data kind; desks talk through precommitment records; research has read-only world-evidence authority; a private computer's data never crosses owners
  - one landing and one deploy at a time; one Mac native build at a time through the lock; builders never run native builds or simulators
  - never pkill; never a bare git stash; never commit in the primary checkout; lanes only; lane/search-ceramic is kept
  - never a review trailer that no review backs
  excluded:
  - the voice-first takes interface and the removal of muting (their own mission, from the owner's description)
  - the Texture root desk, the snapshot streaming rewrite and owner-act enforcement (stopped for the owner in the previous mission; see decisions)
  - TestFlight; Android sign-in and voice in Kotlin; the Mac app
  - any change to search providers, their keys or spending
stations:
- id: X0
  name: Exact moved to upstream
  scope: 'the pin moves from de212e671 (2026-11-16) to upstream HEAD (fb72ddc3a on 2026-11-20, 760 commits). The lead does it in the build tree, since it needs the native build: read the grammar and package-interface diff against our contracts and mobile/exact-package first; re-check patch 0001 (it applies to upstream by git apply --check; never compiled) and drop it if upstream hides syntax; contract build, test web, the native build, proof-real.sh with screenshots read, a phone install. The Apple build was restructured upstream: risk medium-high, unrun. Builders keep working against the old pin until this lands, then rebase. Rollback: the pin file.'
  class: orange
  review: one seat on our diff
  status: working
  note: first in track X by the owner's word. Slices already built against the old pin (X1 to X5) are proved and landed only after they build on the new pin; their builders finish the commit in hand and then rebase. After it lands the pin is moved again whenever upstream has moved a week, as a routine landing.
- id: X1
  name: Edition picks and takes in shared code, no carry-over
  scope: lanes exact-edition-picks and exact-takes as rebuilt; one seat each; real proof with screenshots read; land; phone install
  class: orange
  review: one seat each
  status: working
- id: X2
  name: The About page's Build row
  scope: lane exact-about-build-row 9c8555f7e; proof and review in flight; land
  class: orange
  review: one seat
  status: working
- id: X3
  name: The reader
  scope: 'lane exact-reader, in slices: the read source and text blocks; citations and versions; related; tables and embeds. Each slice deletes its Swift and lowers the ceiling.'
  class: orange
  review: one seat a slice
  depends_on:
  - X0
  status: working
  lane: lane/exact-rest
- id: X4
  name: The bar and the run sheet page models
  scope: lane exact-bar-runsheet, in slices; the player and audio session stay native as a state snapshot and commands; the slice that posts run sheet ops to the server is red.
  class: orange; red for posted ops
  review: one seat; two for posted ops
  depends_on:
  - X0
  status: working
  lane: lane/exact-rest
- id: X5
  name: Mail and files leftovers and the open-pages set
  scope: lane exact-mail-files-rest; dead Swift deleted first; the live mail store's server writes are red
  class: orange; red for the mail store
  review: one seat; two for the mail store
  depends_on:
  - X0
  status: working
  lane: lane/exact-rest
- id: X6
  name: Imported documents (the code's "shelf"), onboarding and settings models
  scope: 'The owner, 2026-11-20: "if you upload a file that''s actually going to your computer, your VM on Choir.news. So uploaded files really shouldn''t be deleted because they''re saved in the cloud." That is true of the Files page (it uploads to the computer) and NOT of the reader''s imports today: an imported PDF or EPUB is kept only on the phone (Application Support/Autoradio/books, AutoradioModule+Books.swift:23). So this station makes an imported document a file on the owner''s computer, with the phone holding a cache; list, search, reading position and read-aloud hand-off in shared code, named for what they are (not "books" or "shelf"); PDF text extraction may need a native op, with its reason. Onboarding and settings page models. Start when two of X3 to X5 have landed a slice.'
  class: orange
  review: one seat a slice
  depends_on:
  - X1
  status: working
  lane: lane/exact-rest and lane/onboard-consent
- id: X7
  name: The Texture editor on what Exact's editor already holds
  scope: 'docs/reference/exact/markdown-editor-and-textflow.md: Exact''s editor holds the draft, the selection and undo. So the field is the draft, and shared code keeps one pair (the field''s text and the revision it descends from); a merge writes into the field''s value and Exact applies it as a minimal edit with the caret kept. Tests for each step before code. Patch 0001 (no syntax visible on iPhone) proved once on the simulator. Known costs: a remote merge clears undo; on Android stock Exact shows Markdown source (owner decision Q5). Textflow and the reflow measure are reader work: use them for the reader''s layout as a slice of X3.'
  class: red
  review: two seats
  depends_on:
  - X0
  status: working
  lane: lane/exact-rest
- id: X8
  name: What is left native, counted and justified
  scope: 'when X1 to X7 have landed: read every remaining non-voice native file; each is deleted, moved, or kept with its reason beside the call; the ceiling is set to what remains and the problem record of 2026-11-18 is closed or restated.'
  class: yellow
  depends_on:
  - X3
  - X4
  - X5
  - X6
  - X7
  status: working
  lane: lane/exact-rest
- id: O0
  name: The unified design, read by the owner
  scope: docs/design/semantic-layer-2026-11-20.md returns; the lead checks it against the as-built survey and the owner's brief, has it challenged by a panel (skills/agentic-consensus) on identity grain and custody, and brings the owner its opening page and decisions. It replaces this file's O and C stations with its own landing sequence in the same change. It rules on lane/story-events-e5 and the stopped E3.
  class: green
  review: a panel on the design; no code review
  status: superseded
  result: 'the design is written (4a1aaeb4c): judgments as tape records with the graph as their projection; happenings, entities (outlets among them), stories and claims in the Autopaper object graph; choir.World with Get, Find, Neighbors, Walk, Ask, Judge; landings L1 (C1b), L2 (the flush writes recorded judgments, 50 vector neighbours, clustering within a flush), L3 (happenings into the graph; the story-events-e5 lane changed, not landed as is: its index is capped at 10,000 events). It rates under 1,000 searches a day at p 0.10 and 2,400 at p 0.50. Not yet read by the owner; not yet challenged by a panel. To amend for the owner''s rulings: a story is one main point; material on the same main point revises it and a change of main point starts a new story, judged by reasoning.'
  note: 'superseded 2026-11-24: events and entities are retired; the work is M2 stations G1 to G6 (docs/design/desks-and-engine-2026-11-24.md)'
- id: O1
  name: One identity space
  scope: 'as the design sequences it: events, their members and the story-to-event and capture-to-event edges in the Autopaper object graph beside stories, captures and entities; one id form per thing with the others resolvable; outlets as objects; the custody tension over management and events resolved in doctrine''s terms; the og_edges id columns declared COLLATE "C". No rewrite of large tables in one step.'
  class: red
  review: two seats a landing
  depends_on:
  - O0
  status: superseded
  note: 'superseded 2026-11-24: events and entities are retired; the work is M2 stations G1 to G6 (docs/design/desks-and-engine-2026-11-24.md)'
- id: O2
  name: Identity as recorded judgments
  scope: event joins and entity identity decided by vectors for candidates, System 1 typed questions with the distribution recorded, and an RLM agent for the unclear cases; merge, split and retire as superseding records, undoable; the flush stays one Jev call. The research.related_story switch is removed. Edges written and never read are deleted or given a reader.
  class: red
  review: two seats a landing
  depends_on:
  - O1
  status: superseded
  note: 'superseded 2026-11-24: events and entities are retired; the work is M2 stations G1 to G6 (docs/design/desks-and-engine-2026-11-24.md)'
- id: O3
  name: The typed library in the cell
  scope: 'the Go surface a research or management cell imports: read an event, an entity, a claim, an outlet, an edge; vector and graph in one call; typed results with ids and provenance; a read''s bounds in its type; custody and disclosure labels enforced by the surface. Proved by the design''s ten questions run on d@e. The first read-only verbs may land before O2 over what exists today.'
  class: red (desk protocol)
  review: two seats
  depends_on:
  - O0
  status: superseded
  note: 'superseded 2026-11-24: events and entities are retired; the work is M2 stations G1 to G6 (docs/design/desks-and-engine-2026-11-24.md)'
- id: O4
  name: Quality read by someone other than the writer
  scope: a standing hand-read sample of joins and attachments scored against precommitted claims (the learning engine's forecast and score), with a status script line; the baselines are in the as-built survey.
  class: yellow
  depends_on:
  - O2
  status: superseded
  note: 'superseded 2026-11-24: events and entities are retired; the work is M2 stations G1 to G6 (docs/design/desks-and-engine-2026-11-24.md)'
- id: C1
  name: How much the paper duplicates itself
  scope: 'docs/evidence/duplicate-stories-on-the-paper-2026-11-20.md: the share of a day''s new stories that report a happening an earlier story already covers, with examples and what each duplicate cost in searches and model calls. Sets C2''s threshold and its expected effect.'
  class: yellow (read-only measurement)
  status: proved
  result: 'docs/evidence/duplicate-stories-on-the-paper-2026-11-20.md: of 982 stories opened in 24 hours, 17.4% duplicate a story of the previous 72 hours and 20.1% are second-or-later on a covered happening; about one published story in five is a repeat; duplicates and follow-ups took 17.3% of web searches, so consolidation alone leaves about 2,800 to 3,200 a day. The management task that decides to open a story is shown only the newest 50 stories (a median 27 minutes), not the 8 hours its prompt promises; the earlier story was on that page for 6 of 171 duplicates.'
- id: C1b
  name: The open decision sees what the paper holds (a stopgap)
  scope: 'to be rewritten on the ontology (owner, 2026-11-20). Before the ontology lands: management''s story page is the window its prompt promises (headlines only, inside the token bound), and the top held candidates of the last 72 hours are offered to the judge, so a held story is fed and not opened again. Lane dup-open-page.'
  class: orange
  review: one seat
  depends_on:
  - C1
  status: superseded
  note: 'superseded 2026-11-24: events and entities are retired; the work is M2 stations G1 to G6 (docs/design/desks-and-engine-2026-11-24.md)'
- id: C2
  name: One narrative per topic
  scope: 'built on the ontology, replacing C1b. A capture whose happening overlaps significantly with what a story already tells (the same happening, a development of it, or a part of the same situation) becomes material for a revision of that story, with what is new since its last version, and no new story opens; the story deepens over time into a single narrative with its history. The unit is the main point (owner, 2026-11-20): material that serves a story''s main point revises it, and a change of main point starts a new story (before an election: momentum, ads, a debate are different stories; election night is the results coming in; the next day is who won). The judgment is made by reasoning over the story and the new material, recorded with its reason, and scored by a hand read; a research run begins from the event''s state and searches the web only for what the corpus does not hold; duplicates already published are linked, not deleted. Search station L2 (a side measurement) was stopped after three send-backs (docs/problems/search-sufficiency-measurement-three-reviews-no-landing-2026-11-20.md); the read-before-send it was preparing, with its record, is built here as part of the one verb (L3).'
  class: red (run acceptance, desk protocol)
  review: two seats
  depends_on:
  - O1
  - O3
  - C1
  status: superseded
  note: 'superseded 2026-11-24: events and entities are retired; the work is M2 stations G1 to G6 (docs/design/desks-and-engine-2026-11-24.md)'
- id: C3
  name: The day's number
  scope: a full UTC day under 1,000 web searches with coverage not lower, read from the search usage history
  class: yellow
  depends_on:
  - C2
  status: superseded
  note: 'superseded 2026-11-24: events and entities are retired; the work is M2 stations G1 to G6 (docs/design/desks-and-engine-2026-11-24.md)'
- id: P1
  name: Stories that cannot publish
  scope: the label carry that keeps twelve stories unpublished since 2026-11-08 (fix at the carry, not the gate); the 502 on loading the private revision (time the read first; then the read stops scanning the whole scope and a timed-out publish is retried; orange); the reply wake (lane reply-wake-fix). Each its own landing.
  class: red (labels, run acceptance)
  review: two seats
  status: working
- id: R1
  name: Operations
  scope: the hourly tick, now also reporting the native ceiling; the Mac build queue at ~/.local/state/choir-buildq; settle open claims at their times (C165, C178, C183); an owner letter with the reporter skill at each real change in the story, naming every expedite; lanes removed when they land or are dropped.
  class: yellow
  status: working
- id: X9
  name: The device probe
  scope: 'on a real phone: the round trip native fact to shared code to native command, and whether shared code keeps running on a locked phone while a speech-playback claim is held; everything after depends on these two numbers'
  class: yellow
  review: none
  depends_on: []
  status: pending
  note: docs/evidence/exact-conversion-audit-2026-11-24.md slice 1
- id: X10
  name: Model configuration and choice in Exact
  scope: the model list, candidates, configurator, listener pipeline, offers, voice choice catalog and setup steps move to shared code; native keeps fetch, load and device facts; about 2,900 Swift lines and 99 tests go
  class: orange
  review: one seat
  depends_on:
  - X9
  status: pending
  note: docs/evidence/exact-conversion-audit-2026-11-24.md slice 2; waits for lanes voice-default and onboard-consent to land
- id: X11
  name: Speaker scoring, enrolment and kept turns in Exact
  scope: scoring and the enrolment state machine in shared code over vectors native returns; native keeps the embedding call and writing the audio file
  class: orange
  review: one seat
  depends_on:
  - X10
  status: pending
  note: docs/evidence/exact-conversion-audit-2026-11-24.md slice 3
- id: X12
  name: Turn policy and hands-free state in Exact
  scope: endpointing, barge-in, the hands-free switch and commit move to shared code driven by time-stamped native events; tests written from the behaviour list, not translated
  class: orange
  review: one seat
  depends_on:
  - X9
  status: pending
  note: docs/evidence/exact-conversion-audit-2026-11-24.md slice 4; every policy threshold is 300 ms or longer
- id: X13
  name: The turn pipeline in Exact
  scope: the turn lifecycle, System 1, the holder, the desk client, the desk context, local acknowledgement prompting, the conversation and the timeline move to shared code; needs a server route that streams the desk answer over WebSocket or a ticketed GET first
  class: orange for the phone; orange for the route
  review: one seat each
  depends_on:
  - X12
  status: pending
  note: docs/evidence/exact-conversion-audit-2026-11-24.md slice 5; the largest slice
- id: X14
  name: Deck rules and remote audio in Exact
  scope: the deck's rules and held list move; the remote player is replaced by Exact's audio element once it has playback rate and an ended event
  class: orange
  review: one seat
  depends_on:
  - X9
  status: pending
  note: docs/evidence/exact-conversion-audit-2026-11-24.md slice 6
- id: X15
  name: The lab harness retired
  scope: the Mac replay tool, the lab config store and fixtures replaced by trace replay in shared tests
  class: yellow
  review: none
  depends_on:
  - X13
  status: pending
  note: docs/evidence/exact-conversion-audit-2026-11-24.md slice 7
decisions_for_the_owner:
- id: Q4
  question: Is the About page's Build row showing the commit and time what you meant by "the actual build"?
  why: the lead read it that way and built it
  options:
  - true
  - an incrementing build number instead
  default: the commit and time
- id: Q5
  question: On Android, is Markdown source with a preview acceptable for the Texture editor until Exact offers more?
  why: stock Exact's editor hides syntax only on the web, dims it on iPhone and Mac (our patch hides it on iPhone), and is plain source on Android
  options:
  - accept on Android for now
  - build a syntax-hiding editor for Android
  default: accept for now; Android is outside this mission
now:
  status: superseded
  closed_on: 2026-12-01
  closed_note: 'the phone pages X0 to X8 landed or are carried by docs/definitions/choir-finish-the-move-to-exact-2026-11-27.md; the conversation logic X9 to X15 is not built and moves there as later stations; the ontology track went to the first design. Its P1 label carry and R1 were not determined. Audit: docs/evidence/old-missions-audit-2026-12-01.md. The rest of this card is as it stood before the audit.'
  as_of: 2026-11-24T02:21Z
  slice: lane exact-rest (reader, editor, run sheet, clips, notebook, pages, mail out of Swift) in its second two-seat review; onboarding's enrolment logic moving to Exact in lane onboard-consent; X9 to X15 (the conversation logic beside the voice) wait for the voice lanes to land
  source_ref: origin/main 8578a1aa8 plus docs
  deploy_identity: staging and the paper on 8578a1aa8 (the publish load fix); the owners iPhone on the takes build
  candidate: none frozen
  conjecture:
    claim: most of the paper's web searches are first runs of stories about happenings it already covers or already holds captures for; when a joining capture becomes a new version of the existing story and a run starts from the event's state, first runs a day fall by at least 40% and web searches fall under 1,500 a day within two full UTC days of C2's deploy, with distinct happenings published a day not lower than the week before
    test: scripts/status-hourly --history for searches; the paper's run ledger for first runs; the duplicate measure for happenings
    edge: missing_oracle
    edge_note: nothing today says which stories report the same happening; C1's hand read is the first oracle, and the claim can survive falsely if "distinct happenings" is counted by the same judgment that merged them
    observer_upgrade: a hand-read sample of merged and unmerged pairs by a reader that did not make the judgment (O4)
    scope_if_supported: consolidation is the main lever on search volume; continue to C3
    ledger_id: C183
    status: untested
  believed_state: after exact-rest, 19,280 Swift lines and 669 tests remain; an audit says about 55% of the lines and 369 of the tests can move, and names the narrow native interface that is left (docs/evidence/exact-conversion-audit-2026-11-24.md). The ontology track of this mission (events, entities) is superseded by the desks and engine design
  main_uncertainty: the native-to-shared round trip and whether shared code runs on a locked phone (X9); Exact lacks a streamed POST response, a native push, and playback rate and ended on its audio element
  next_observation: the exact-rest re-review; the first native build with the lanes merged; the X9 probe on the owner's phone
  blocker: none
  next_action: land exact-rest when accepted; run X9 in the first device build; start X10 when voice-default and onboard-consent have landed
operating_notes:
- 'Roles: the lead orchestrates; Sonnet subagents build in lanes (cd /Users/wiz/Dev/go-choir && git fetch && lane new <name> --base origin/main); Opus only for open design. Review seats are in CLAUDE.md: seat 1 Gemini 4 Hydrogen through the official agy CLI (a Sonnet subagent on a rate limit), seat 2 DeepSeek through the agentic-consensus runner on a frozen copy; orange one seat, red two. After two send-backs of one mechanism, change the mechanism, not the patch.'
- 'Page moves: rewrite from what the page must do, then delete the Swift; nothing carried over; account ownership (accountGeneration, writeCurrent, the wipe list) from the first commit; tests red before code; slices that each lower the ceiling. The lead runs the one native build and the simulator proof through the queue and reads the screenshots.'
- 'Go compiles and tests on the Node A build machines (ssh choir-runner; each builder its own directory), never the Mac; gate scripts on the Mac need GOFLAGS=-mod=mod. Before a landing run the tree-scanning checks too (the objectgraph registry test, the Nix vendor hash): docs/problems/train-landed-red-objectgraph-registry-and-vendor-hash-2026-11-20.md.'
- 'Production differs from tests in collation (en_US.UTF-8): no text range predicate on ids. A builder''s report is a claim: see the suite''s ok line and the screenshots yourself, and enter the calibration claim first (next free id C186).'
- 'Before any landing or review of a rebased lane: `git diff origin/main...HEAD --stat` (three dots) must list only the lane''s own files, and `git diff origin/main HEAD -- CLAUDE.md docs/definitions docs/calibration` must be empty apart from the lane''s own edits. A builder squashed with `git reset --soft origin/main` after a fetch and its commit reverted a day of main (caught by review, 2026-11-20). Builders squash by rebase or cherry-pick onto a fresh lane, never by soft reset.'
- 'Before a landing that touches a non-Go file (a prompt overlay, YAML, JSON, a contract): find every test that depends on it by any route (grep the basename over test files; for a prompt, the size and byte-stability tests in internal/agentcore and the role tests in internal/yaegikernel) and run those packages. d8367e2c8 and its first repair each landed red this way (2026-11-21).'
- Waits use a file's content or age, never pgrep -f (it matches its own command line). State times only after date -u.
receipts:
- 'previous goal: git-history-archive/definitions/choir-exact-search-entities-2026-11-20.md (superseded by this file; its landed_this_thread list is the record of what landed on 2026-11-20)'
- 'evidence of 2026-11-20: semantic-layer-as-built, semantic-layer-prior-art, research-runs-with-nothing-new, event-join-rate-hand-read, who-sends-the-web-searches (docs/evidence)'
- 'letters: docs/reports/overnight-exact-search-entities-2026-11-20.md'
---

# The Exact cutover and the ontology: the mission of 2026-11-20

Standing: governing | kind: wanted | settled-by: owner 2026-11-20, quoted in this file's authority field (line 5); live in docs/archive/ACTIVE.md | note: its ontology track is replaced by choir-first-design

Two goals, in the owner's words: finish the cutover to Exact, and finish the
search and ontology work, which is events and entities with a surface agents
can query from their cells.

They are one mission because they share one failure. Each was asked for many
times and each was built in pieces that never added up: an app written in
Swift under Exact pages, and events, entities and vectors that do not join.
The previous goal treated both as lists of stations and landed many of them
without closing either gap.

What is different here.

The cutover runs wide, not deep. A moved page carries nothing over from the
Swift build, by the owner's ruling, so the carry-over that sent every move
back to review is gone. Pages are rewritten from what they must do, in
slices, by several builders at once. The count of non-voice native lines is
reported every hour.

The ontology is designed once, from the ground up, before more is built on
it. The system already has a registry of kinds with custodians, a tape,
vectors, System 1 and agents that write Go in a cell. The design decides
what a story's semantic representation is and makes every thing an object in
one identity space. Identity is a recorded judgment that can be undone, not
a hash. The owner reads the design's opening page before red work starts.

Search follows from the ontology. The paper spends its searches on first
runs of stories. If a happening has one story that grows, and a run starts
from what the paper already holds about that happening, the searches that
remain are for what is new. That is the conjecture, entered as C183.
