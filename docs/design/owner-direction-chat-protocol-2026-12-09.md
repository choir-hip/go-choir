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

What the research found, the recommended shape and the questions it could
not settle are in the report and the design sketch; this file holds only the
words and their reading.
