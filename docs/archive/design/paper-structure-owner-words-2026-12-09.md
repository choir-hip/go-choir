# What the owner has said about the paper's structure, in the owner's words (2026-12-09)

Standing: superseded | kind: wanted | settled-by: superseded 2026-12-16 by the full verbatim rulings archive R1–R100 and the rectified learning doctrine | replaced-by: docs/design/owner-rulings-2026-12-09.md

> **Superseded 2026-12-16.** This early 2026-12-09 extract stopped at R24 and
> referred to an out-of-repo rulings file. The full verbatim rulings R1–R100
> now live in [owner-rulings-2026-12-09.md](../../design/owner-rulings-2026-12-09.md),
> consolidated into [learning-engine.md](../../learning-engine.md) and
> [world-machine-spec-2026-12-10.md](../../design/world-machine-spec-2026-12-10.md).

Owner words and the reader's readings are kept apart. A line in quotation marks is the owner's, checked character for character at the cited line; a line starting "Reading:" is the reader's and is not the owner's. Cites are paths under `docs/`. "Rulings" is the owner's interview of 2026-12-09, now checked in at [owner-rulings-2026-12-09.md](../../design/owner-rulings-2026-12-09.md). The facts about the code are in [paper-redesign-fact-base-2026-12-09.md](../../design/paper-redesign-fact-base-2026-12-09.md).

## 2026-10-20

- Lead's recommendation, not the owner's: "I recommend defining an event as one incident in one place at one time, with later developments as new linked events." (reports/owner-decisions-digest-2026-10-20.md:29)
- The owner's answer to the whole digest: "1-7 yes, your recommendations. 8-16 also yes, agree with your recommendations" (reports/owner-notes-2026-10-14.md:575-576)
- Reading: the owner agreed to the lead's definition; the sentence is the lead's.

## 2026-11-03

- On the root desk setting: "is important for other reasons, to have system wide understanding for each user" (evidence/switch-audit-2026-11-03.md:82-83)
- Reading: the owner wanted the root desk.

## 2026-11-20

- "we should be revising not making new stories" (definitions/choir-exact-cutover-and-ontology-2026-11-20.md:115)

## 2026-11-22

- "events can span over time and space. locality is a fallacy" (design/first-design-path-2026-11-22.md:84-85)
- "just one bucket from which any symbol can be associated with a story" (definitions/choir-exact-cutover-and-ontology-2026-11-20.md:85)
- "no need to model events and entities as separate things" (definitions/choir-exact-cutover-and-ontology-2026-11-20.md:85)
- "textures reference textures is the essence of it" (definitions/choir-exact-cutover-and-ontology-2026-11-20.md:90)
- "each texture agent would be a sub-rlm of the root texture. enabling messaging." (design/first-design-path-2026-11-22.md:379-380)
- "the root texture would be in charge of predicting the future of the autopaper. it would do much of what management is doing now." (design/first-design-path-2026-11-22.md:380-382)
- On how the root desk is kept up to date: "it should get events. debounced." (definitions/choir-exact-cutover-and-ontology-2026-11-20.md:88)
- Reading: the owner described the root Texture as the parent of the story Textures, fed by events.

## 2026-11-23

- "The root texture rlm is for keeping the high level understanding." (design/design-session-2026-11-23.md:11)
- "It replaces much of management." (design/design-session-2026-11-23.md:11)
- "Yes, root texture is autopaper front page (for paper computer) and edition for user computers." (design/design-session-2026-11-23.md:28)

## 2026-11-24

The goal file dates each of these 2026-11-24.

- "1. one texture desk. stories are addressable" (definitions/choir-first-design-2026-11-22.md:108)
- "yes, capture would be its own desk. not texture or research" (definitions/choir-first-design-2026-11-22.md:167)
- "the capture desk own the graph custodian. yes, record that as a ruling" (definitions/choir-first-design-2026-11-22.md:171)
- "remember, in the redesign management doesnt decide captures. mgmt is currently overloaded and thats the problem" (definitions/choir-first-design-2026-11-22.md:105)
- Reading: the owner wanted a capture desk of its own and management out of deciding captures.

## 2026-12-08

- "the corpus graph is evolving towards nowcasting and forecasting the world. we learn dependability of entities, sources, and claims" (design/owner-direction-autopaper-scale-and-learning-2026-12-08.md:206-208)
- "deduping is an object graph level concern" (design/owner-direction-autopaper-scale-and-learning-2026-12-08.md:181)
- "scaling should be done with multiple vms and the right protocol for desk-to-desk comms across vms" (design/owner-direction-autopaper-scale-and-learning-2026-12-08.md:62-63). The owner's own sentence in that file opens with "perhaps".

## 2026-12-09

Ruled by the owner:

- R22: "we have to redesign this from the top, from first principles." (rulings:38)
- "I think I was wrong to say story desk. I meant story texture, which is just within the desk, within the texture desk." (rulings:41)
- "Yes, we need persistent, addressable RLM." (rulings:43)
- "I thought a story texture already is a persistent, addressable RLM, a subrlm of root texture. That's my design But the code may not be my design." (rulings:43)
- R23: "And chiefly the history, nowcast, and forecast have to be committed through the 4-stroke learning engine pre-commitment records protocol via the RLM into the object graph." (rulings:46)
- "Yes, the front page is a rendering of the front page RLM's nowcast." (rulings:47)
- R24: "just to be clear, the point is not to make every story follow any prescribed format, right? So the building the data structure in the object graph, that's really what we're working on right now. We're not working at the level of the story style guide." (rulings:48)

Said as a question or with "maybe", not ruled:

- "And maybe this is meaning that the front page is one desk. That is basically the root texture for the whole platform." (rulings:39)
- "And then beats can be running on different VMs, and stories can be running on the same VM as a beat or different." (rulings:39)
- "So I think a beat is an R11, right?" (rulings:42). The passage goes on about a sub-RLM for each beat and one under it for each story texture, ends in a question, and has no recorded answer.
- "a desk which is tracking the story should be predicting, or should be claiming, like, what the state of the world is and what it expects to come next" (rulings:38). It ends "How does that sound?" and no answer is recorded.
- "Scores are on the graph, but have to be given by agent desks" (rulings:35). Marked not ruled there.
- "scoring is a function done in the repl" (rulings:35). Marked not ruled there.

Reading: in the owner's design a story is a Texture, a persistent, addressable sub-RLM of the root Texture. The beat level, separate VMs and who scores whom are proposals the owner has not yet answered.

## Left out

- The 2026-10-20 sentence "One event is one incident, one place, one time; later developments are new linked events" is the lead's, not an owner quote.
- Owner words on "the middle form", on scoring the front page against the world, and on the root waking on events beyond "it should get events. debounced.": none found.
