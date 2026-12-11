# The owner's direction: messages between people in the chat-agent app, as a protocol Choir computers also speak (2026-12-09)

Standing: governing | kind: wanted | settled-by: the owner's verdict on the research report docs/research/chat-protocol-2026-12-09/README.md and on the decisions of the goal file draft docs/definitions/choir-chat-protocol-2026-12-09.md

The owner's words of 2026-12-09 that start two related research programs,
whole and unedited, then the lead's reading of the second. The words are the
authority; a reading is the lead's and may be wrong. The first program
(post-quantum encryption) has its own lane and report; this file is the
direction for the second.

## The words

> i have 2 more related research programs. first, we need to upgrade encryption of everything to post-quantum. see the news from the last week on this. i think we should use a hybrid system? but idk what libraries we should use for this and how. what decisions to be made. secondly, though dependent on this, is to enable mike to support dms between users. this is a major feature. i mean, its kinda bizarre that chatbots dont also function as chat apps. eg oai and anthropic heavily use slack, rather than rebuild it into their platform. well, we shouldnt aim to build it yet, but to research and design how such a group chat in the chat agent app would work. like, should we have a chat server as another service vm? we should make it a protocol that choir vms can also interact with. in that sense, how does it relate to the desk-to-desk (cross-vm) four stroke learning engine precommitment records protocol? it could be a subset of it. or perhaps an unconstrained variant? or maybe smarter to keep them separate?

## The lead's reading (an interpretation, not the owner's words)

- **Research and design, not building.** "we shouldnt aim to build it yet,
  but to research and design". Nothing is built, installed, signed up for or
  deployed by this program.
- **The feature is direct messages between users of Mike, and group chat.**
  The owner says "dms between users" and then "such a group chat in the chat
  agent app"; the reading is that both are wanted and that the design covers
  one-to-one and group conversations.
- **The observation behind it:** a chat-agent app is already a chat app with
  one human in each conversation, and the companies that make such apps talk
  to each other in a different product.
- **It depends on the post-quantum program** for its cryptography. This
  program states what it needs and does not choose algorithms or libraries.
- **A chat server as a service VM is a question, not a decision** ("like,
  should we have ...?").
- **It is a protocol, and Choir computers are participants** ("we should make
  it a protocol that choir vms can also interact with"). The design lives in
  this repository for that reason; what would later live in Mike is named in
  the report.
- **The relation to precommitment records is asked three ways and left
  open:** a subset of the desk-to-desk records protocol, an unconstrained
  variant of it, or separate. The owner calls that protocol "desk-to-desk
  (cross-vm)"; what of it exists across computers today is a fact the report
  checks in the code and does not assume.

## The words, later the same day (dictated)

> perspective on this is that Mike, which really does need to be renamed, with a name to be determined, and choir and auto radio are converging. So Mike is a familiar chatbot interface. The choir desktop and auto radio are new, in some ways retro experiences. But they both use the same infrastructure and fundamentally the same model. I mean, agent has computer, or with choir, computer has agent. But they're going to interoperate. And by making the Mic app, the chat app, a group chat app, and with encrypted hybrid post-quantum encryption, then the onboarding for an organization is for everybody to use the chat app, which has the agent platform built into it. And then, of course, we just expand by making the VM of a Mic workstation actually happen to be a choir computer. That's another one of our planned things, which is convergent. But even before we do that, once we make Mic into a group chat, then we can put Mic onto the App Store. As I said, we need to rename it, but that's what makes it compelling as its own app, rather than just another GPT or Claude Code clone.

"Mic" is the dictation's spelling of Mike (the interface's reading, not the
owner's).

## The lead's reading of the later words (an interpretation)

- **Group chat is what makes the chat app its own product.** It is the
  reason to put it on the App Store ("rather than just another GPT or Claude
  Code clone") and it is how an organisation is onboarded: "everybody to use
  the chat app, which has the agent platform built into it".
- **The encryption is hybrid post-quantum**, stated as part of the feature.
- **Mike, Choir and Autoradio converge on one infrastructure**: "agent has
  computer, or with choir, computer has agent", and "they're going to
  interoperate". A Mike workstation is planned to become a Choir computer.
  So the protocol and its identities must not assume Mike's workstation as
  it is today: a member's agent may run on a Mike workstation now and on a
  Choir computer later with no change to the protocol.
- **An order is implied, not ruled:** group chat with hybrid post-quantum
  encryption; then the rename and the App Store; then the workstation
  becomes a Choir computer. The App Store step comes "even before" the
  workstation change.
- **The rename is the owner's, "to be determined".** This program proposes
  no name; it lists what a rename touches.

## The words, after reading the first research summary (the same day)

> it should be built to be federated... so anyone can host a server and the servers can interoperate.
>
> yes, group chat is a conceptual problem. because whose users agent? and once you have compute, then its which workstation are you in. and if you have a shared agent, what are the rules about interacting with it? does it respond on its own or do you @tag it? perhaps you totally separate human dms from agent threads, so agents dont directly respond in the human dm space, but do generate transcluded artifacts which link to their threads
>
> like, i wouldnt want another dev to have access to this claude thread, but there could be a shared thread that has comms with this one that is a relationship between me and that dev

Added a few minutes later (verbatim):

> basically, human dms are addressable data services that agents can send requests to. this works where agent-in-the-chat doesnt because humans start to ignore too much text, but embedded content is fine to skim

Added next (verbatim):

> by making the chat human only, with ai generated content as embedded content, you maintain the ux api of messaging. and you also enable users to use the ux mode of the chatbot era, to chat to their agent to apply as linked content, new/changed embedded content which can embed in human chat threads (its just a link after all), so users have the same power as the @tag to agents has, it is just distributed into their private agents. and in an org, compute can be shared, so teams can manage a vm or multiple as a shared resource. each of their private agents would have a handle into the shared resource, and can cooperatively coorganize.

## The lead's reading of those words (an interpretation)

- **Federation is a requirement, not an option.** "anyone can host a server
  and the servers can interoperate". This overrides the first report's
  default of rooms living at one home we run: we may run one home, and the
  protocol is federated from its first version.
- **The owner names the problem with an agent in a group:** whose agent it
  is, whose workstation it runs in, what the rules are for a shared agent,
  and whether it speaks unasked.
- **A different model is put forward, with "perhaps":** people's
  conversations and agents' threads are separate. An agent does not answer
  in the people's conversation. It makes artifacts that appear there,
  transcluded, each linking to the thread it came from.
- **A person's agent thread is private to them.** "i wouldnt want another
  dev to have access to this claude thread".
- **A shared thread is a relationship between two people** that "has comms
  with" each one's private thread. What that is, who writes to it and what
  authority it has is left to the design.
- **The two added paragraphs define the model.** The chat is human only
  and stays a plain messaging protocol. AI-made content appears as
  embedded content, which is a link to something an agent made; it can be
  new or changed. The reason is attention: people stop reading an agent's
  text and can skim an embed. A person gets what an @tag would give by
  asking their own private agent, whose work then appears in the
  conversation as their embed; nobody summons another person's agent.
- **A conversation is an addressable service that agents send requests
  to.** The report reads this with the paragraph after it: the service's
  interface is messaging, and an agent's request reaches it through the
  agent's own person, who posts or does not.
- **An organisation shares compute, not an agent.** A team manages one or
  more machines; each member's private agent has a handle into them, and
  the agents co-organise. The report reads the handle as the doctrine's
  custodian lease and the co-organising as precommitment records.
- **The "shared thread ... that is a relationship between me and that
  dev"** is read as the conversation between the two people, in which
  each posts what their own agent made.
- The "perhaps" makes this a direction to design and compare honestly, not
  a ruling. The revised report treats it as the lead option and keeps the
  first report's agent-as-a-member design beside it.

## Two questions, after the revised report (the same day)

> should we just use a messaging system already built like matrix?

and right after:

> or atproto?

## The lead's reading of the two questions (an interpretation)

- The first report set Matrix aside when agents were members of rooms.
  The chat layer has since become a plain, federated, human-only
  messaging protocol, which is what existing systems already are. So the
  question of building against adopting is open again and is answered in
  its own appendix, with the case for adopting argued as hard as the case
  for building.
- "or atproto?" is read as asking about the AT Protocol both as a whole
  and in parts: its identity layer, its personal data servers as homes,
  and its records as a place for embeds, beside a separate encrypted
  messaging layer.

## On the Matrix recommendation and its "two-week" experiment (the same day)

> not two weeks of work. two days really. two hours honestly. should we consider libsignal instead? i think it is already post-quantum. or we can look into another path. what have others done for this promblem? https://blog.cloudflare.com/serverless-matrix-homeserver-workers

## The lead's reading (an interpretation)

- The time estimates in the report were for a human team and are wrong
  for this work. Estimates are given in agent-hours from here on, and
  "two hours honestly" is read as leave to try the experiment in scratch,
  which was done.
- libsignal is to be considered as the cryptographic core, and the
  question widened to what others have done.
- The linked post is to be read as a possible path: a Matrix homeserver
  without a server to run.

## The ruling on the hybrid handshake

After the second experiment and the post-quantum program's review of
it, the owner picked, from options put by the interface: "Cheap
groundwork only". As relayed: write the handshake's specification, add
the fail-closed checks and the identifier binding, run the standard
test vectors and a cross-test; no app work.

The lead's reading: the post-quantum program's items 1 to 5 and
nothing in the chat app or the SDK's crypto layer. Done in
[the specification](hybrid-olm-handshake-spec-2026-12-09.md) and
appendices T and U of the report; the code stays in scratch.

## SimpleX

Later the same day: "also, more chat research: instead of matrix, how
does simplex compare: https://github.com/simplex-chat/simplex-chat".

The lead's reading: SimpleX is to be put against the same eight
criteria as Matrix, as a room layer and as a source of parts, with its
post-quantum state checked from its own sources. Done in appendix V of
the report; the recommendation did not change.

## Three answers (2026-12-10)

The interface asked three things before any work in the Mike repository:
(1) leave to change that repository, (2) the name, (3) whether Matrix with
our own handshake is still the direction. The owner had just said:

> basically, i dont want to do work on choir proper right now... but on mike

and, of the name: "ok, no rename now." Then the answer:

> yes on 1 and 3. for 2: name, defer rename

## The lead's reading (an interpretation)

- The Mike repository may be changed for this work, under its own rules.
- Stock Matrix homeservers with our own hybrid handshake is the direction.
  The post-quantum program's conditions on it are not lifted by this.
- The rename waits. Nothing that fixes a name is made meanwhile.

What the research found, the recommended shape and the questions it could
not settle are in the report and the design sketch; this file holds only the
words and their reading.
