# The owner's direction: Autopaper at scale, the protocol between computers, and what the paper learns (2026-12-08)

Standing: governing | kind: wanted | settled-by: designs the owner accepts for Autopaper's data architecture, the desk protocol across computers and the learning plan; drafts are docs/design/autopaper-data-architecture-2026-12-08.md, docs/design/desk-protocol-across-computers-2026-12-08.md and docs/design/learning-paper-edition-radio-2026-12-08.md

The owner's words of 2026-12-08, in the order given, each with the lead's
reading. The words are the authority; a reading is the lead's and may be
wrong. The same day's rulings on hosts are in
[owner-direction-three-hosts-and-a-minimal-home-2026-12-08.md](owner-direction-three-hosts-and-a-minimal-home-2026-12-08.md).

## Autopaper is its own system, designed for a million times today's scale

The owner, 2026-12-08: "I want to note cognitively the importance of this
work right now, that improving the data architecture of the auto paper is
essential. Now, I've kind of been making a mistake, we could call it an
intentional mistake, to try to keep auto paper relatively similar
structurally to the user VMs. And it's not true at all, right? It should be
designed specifically, but that was just because I wanted to build a kind of
arbitrary or flexible system. And auto paper is like the test of autoputer
in that sense. But now that we're thinking about it, really, we've long had
the intention to scale up auto paper, not just 10x, but like 1,000,000x over
time, right? This is meant to be this global OSINT system for the people.
And auto radio is like free access for everyone running on models on their
device. And then if you want to contribute your voice, give your own take,
then you could publish. And I think strategically I want to bundle
publishing with having your VM in the cloud, just so that everyone's on the
same tier. And then, of course, we can let people run VMs on their own Macs,
and that can be a way to, like, you can get credits. So however much it
costs, you can then basically have more token compute credits if you're
running your VM on your own desktop rather than on our infrastructure. And
of course, we'll still be synchronizing a state on our platform so that if
the user's desktop goes down, we can still serve them as well. And then they
have backup, they have durability, they have access from other devices like
their phone. And they can use their phone to drive computer use, right? They
can do computer use on their local device and have a residential IP."

Earlier the same day, on the paper's 82 GiB store: "shouldn't the paper VM
be slim, and then most of the data just goes into Postgres eventually, and
then we have the tape as cold storage, and then we just have a recent
segment of the tape." On captured data: "put all the captured data in ...
S3"; then, on learning the captures are already outside the VM: "we don't
need to rush about moving the capture data to S3 then." On restoring the
paper's store: "restore doesn't need to work at 82 gigabytes ... the current
situation is something that we can just deal with as a special case, as we
then create a permanent, durable solution where we're never needing to
restore 82 gigabytes."

The lead's reading:

- Autopaper is not a user's computer with more data. It is the platform's
  own data system and is designed as one, for growth of six orders of
  magnitude. Keeping it shaped like a user's computer was a deliberate test
  of the general system; that test has given its answer.
- Autoradio is the free tier: models on the listener's device.
- Publishing comes with a computer in the cloud; everyone who publishes is
  on that one tier.
- A person may run their computer on their own desktop and earn credits
  toward model use for doing so. The platform still keeps their state in
  sync, so it can serve them when the desktop is off, from any device.
- A phone can drive computer use on the person's own desktop, which has a
  residential address.

Later the same day, on how the paper scales: "perhaps scaling should be done
with multiple vms and the right protocol for desk-to-desk comms across vms.
this is how users agents would interact as well".

The lead's reading: the paper grows by adding computers, not by becoming a
different kind of system. What is missing is one protocol by which a desk in
one computer talks to a desk in another. The same protocol carries the
paper's own newsrooms and people's agents talking to each other and to the
paper, so it is designed once, for strangers as well as for our own
computers.

On the protocol and on learning, the same day: "the precommitment records
protocol is of course correct. philosophically it includes other terms like
psa and now 'four stroke learning engine'. every message must be a learning
signal". And: "the paper itself needs an upgrade on its learning process...
do we have docs for a plan for this? and user edition and autoradio desk
learning needs to improve as well".

The lead's reading: the protocol between computers is the precommitment
record, not a new thing. Every message that crosses is a forecast that some
outcome later settles, so no message is only traffic. The paper's learning,
the listener's edition and the Autoradio desk each need a plan to run all
four strokes.

On what the paper learns: "for the paper, the goal is to learn do-say scores
for entities and sources. thats basically the 'trust' which gets learned for
everything. indeed, the point is to learn trust. thats 4 stroke learning
theory".

The lead's reading: the paper's product of learning is a do-say score for
each entity and each source: how far what it says matches what then happens
or what it then does. That score is the trust stroke. Forecast, outcome and
lesson exist to produce it. The same holds for every other actor: a desk, a
publisher, another computer.

On prediction and the root: "likewise, we should learn to predict what news
is coming next, which stories will be prominent. this type of stuff is owned
by the autopaper root texture, right? well, what does root texture mean with
multiple autopaper vms?"

Open question, the owner's, to be answered by the design: what the root
Texture is when the paper is several computers.

On scoring prominence: "the paper chooses the front page, but not randomly.
we must beat the market for news front pages. and that means tracking the
worlds events. so we can absolutely use the corpus ('the front page' is a
filter on the corpus) to score prominence."

The lead's reading: the corpus is the teacher for prominence. The world's
front pages are in it, or must be. The paper forecasts which stories will be
prominent; the corpus later shows what the world's front pages carried. The
goal is to beat that market: to have the story first and to rank it right.
The paper's own front page is a filter over the same corpus, so it is scored
by the same measure as everyone else's.

Correcting the lead, who had raised "chasing the herd" as a risk: "what i
mean is, of course we are measuring things over time. the autopaper front
page is a commitment to cover the world's key events. the reason its all
osint is its all stuff that is common knowledge. if we show wacky or boring
stories on the front page why are we even doing it? so, we arent chasing the
herd (other sources), we are following what is heard around the world. as we
scale up we will be capturing more and more of the osint universe, but the
key is that everything has multiple sources covering it"; "i think youre
trying to solve for a bias which isnt there".

The lead's reading: the front page is a commitment to cover the world's key
events, and a key event is one many sources cover. Agreement with what the
world's sources carry is the goal, not a bias to correct. The measures are
coverage of what is heard around the world, and how early, tracked over
time. No term in the score penalises agreement.

On attribution: "many of our current sources are themselves aggregators";
"indeed, we actually need to do a better job of extracting sources from
sources"; and, when the lead filed that as a later tactical item: "well, it
actually isnt. its key for attribution and trust learning"; "and for
structuring the object graph".

The lead's reading: attribution is structure. The chain from a capture to
its original publisher, to the entity quoted and to the document cited is
the edges of the Autopaper object graph. Do-say scores sit on source and
entity nodes, and a settled claim moves the originator's score, never the
relay's.

## Order: core before product

The owner, 2026-12-08, on the order of the campaign: "i realize that we need
all these infrastructural and core improvements before we return to product
work. well, we got on the app store with the last architecture. now we need
to build for scale".

The lead's reading: the three missions authored from this day's direction
([durable hosts](../definitions/choir-durable-hosts-2026-12-08.md),
[Autopaper at scale](../definitions/choir-autopaper-at-scale-2026-12-08.md),
`learning and trust` (`choir-learning-trust-2026-12-08.md`, in git history prior to 2026-12-16))
come before the return to app and product work. The campaign carries the
ruling.

## Later the same day: the paper's desktop, deduplication and the graph first

Added 2026-12-08 night. The words below were given after the sections above
and are appended without changing any of them. Where a reading here differs from
an earlier one, the owner's words govern and the earlier reading is superseded
in the two mission files named at the end of this section.

### The paper's computer as a desktop, and deduplication in the graph

The owner, 2026-12-08, on whether two paper computers may sit on one account:
"hmm, currently we dont have the autopaper computer linked to my account...
maybe it should be, that would basically show a desktop for autopaper,
giving autopaper app effectively a gui admin panel.... we can make apps for
controlling eg model config and other autopaper parameters (later)"; "then
any user can have those apps control their autopaper edition parameters with
the same thing. and indeed, as we are making autopaper a continuous learning
system, showing all these parameters and statistics in the desktop and
accessible agentically (in-repl, they can be used by arbitrary agent desks)
is key."

On dividing sources between newsrooms: "and how exactly are we divvying up
the sources? having multiple desks shouldnt increase duplicate stories
because deduping is an object graph level concern".

The lead's reading: a paper computer is reachable as a desktop by its owner,
so Autopaper's parameters and statistics are apps in that desktop, and the
same apps serve any person's edition. They are also modules a desk can call.
Whether two events or stories are the same one is decided in the Autopaper
object graph, by its custodian, for every newsroom at once. Today it is
decided inside each computer: an event's id is made from the computer's id
and its opening capture (internal/agentcore/event_layer.go), so two
computers cannot agree. Moving that identity to the graph comes before, or
with, the second paper computer; then how sources are divided is a matter of
load only.

On the paper's account: "we already have linked accounts/ multiple sign on.
so linking a paper account to a users account is natural."

The lead's reading: the paper has its own account, held in the owner's set
of signed-in accounts (internal/auth/account_set_store.go); every newsroom
computer belongs to that account. A durable grant ("these people may
administer this paper") is a later question.

### The corpus graph is primary; the learning is graph learning

The owner, 2026-12-08: "hmm, i realize that for the learning really we are
doing graph learning. we need to think of it that way. the autopaper is
really to be thought of as secondary to the corpus graph. the corpus graph
is evolving towards nowcasting and forecasting the world. we learn
dependability of entities, sources, and claims".

The lead's reading: the system's primary object is the corpus graph, not
the paper. The graph's job is to say what is happening now and what will
happen. What is learned sits on the graph: the dependability of each
entity, each source and each claim. A paper, an edition and a newsroom are
readers of the graph and contributors to it. Missions are organised around
the graph, with the papers as its clients.

### Accelerate: prerequisites, then the object graph and trust, then scale

The owner, 2026-12-08, about 23:15Z: "lets accelerate scaling the paper. the
prerequisites are important. its all about the "object graph" -- learning
trust. then we can scale tokens and sources and. yes, start another
orchestrator. and note that i think our token bottleneck can temporarily
grow, since we can keep running swe-2-flash while adding opencode new
temporary free models muse-ember-1.1-free and subq-savant-1.4-free (test that
they work first ofc; then we have to learn their limits so we dont overuse
them)".

The lead's reading (a reading; the sentence ends at "and." and the owner's
list after it is not complete in the words):

- Order: first the prerequisites, then the object graph and trust learning,
  then scaling tokens and sources. "The prerequisites" is read as the work
  that cuts the paper's own writes and keeps its store small: run memory
  written once a turn, source references written only when they change, and
  retention as tape operations. The words do not name them; the measurement
  of the same day does.
- "its all about the object graph -- learning trust" is read with the
  ruling above that the corpus graph is primary: the missions are drawn
  around the graph and trust, and the newsroom's computers are its clients.
- Several paper computers are the way sources are scaled, so the second
  paper computer sits in the third step; it still needs graph-level event
  identity from the second (see the deduplication ruling above).
- "Start another orchestrator" is a process act of the lead and changes no
  mission.
- The two named free models are a temporary source of tokens in the third
  step. "Test that they work first" and "learn their limits so we dont
  overuse them" are read as gates on any use. Nothing in the owner's words
  says the vendor's terms allow the use; that is a separate question the
  newsroom mission records as a gate and as a decision.

These words are carried by two missions: `the Autopaper object graph and
trust` (`choir-learning-trust-2026-12-08.md`, in git history prior to 2026-12-16) (identity,
attribution, dependability, nowcast and forecast) and [the newsroom at
scale](../definitions/choir-autopaper-at-scale-2026-12-08.md) (prerequisites,
several paper computers, the paper's desktop, then tokens and sources).
