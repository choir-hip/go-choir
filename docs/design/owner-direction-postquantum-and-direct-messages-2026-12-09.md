# The owner's direction: post-quantum cryptography, and direct messages in Mike (2026-12-09)

Standing: governing | kind: wanted | settled-by: the owner's verdict on the research report docs/research/postquantum-2026-12-09/README.md and on the decisions of the goal file draft docs/definitions/choir-postquantum-2026-12-09.md

The owner's words of 2026-12-09 that start two research programs, whole and
unedited, then the lead's reading of the first. The words are the authority;
a reading is the lead's and may be wrong.

## The words

> i have 2 more related research programs. first, we need to upgrade encryption of everything to post-quantum. see the news from the last week on this. i think we should use a hybrid system? but idk what libraries we should use for this and how. what decisions to be made. secondly, though dependent on this, is to enable mike to support dms between users. this is a major feature. i mean, its kinda bizarre that chatbots dont also function as chat apps. eg oai and anthropic heavily use slack, rather than rebuild it into their platform. well, we shouldnt aim to build it yet, but to research and design how such a group chat in the chat agent app would work. like, should we have a chat server as another service vm? we should make it a protocol that choir vms can also interact with. in that sense, how does it relate to the desk-to-desk (cross-vm) four stroke learning engine precommitment records protocol? it could be a subset of it. or perhaps an unconstrained variant? or maybe smarter to keep them separate?

Later the same day, dictated (the dictation writes "Mic" for Mike):

> perspective on this is that Mike, which really does need to be renamed, with a name to be determined, and choir and auto radio are converging. So Mike is a familiar chatbot interface. The choir desktop and auto radio are new, in some ways retro experiences. But they both use the same infrastructure and fundamentally the same model. I mean, agent has computer, or with choir, computer has agent. But they're going to interoperate. And by making the Mic app, the chat app, a group chat app, and with encrypted hybrid post-quantum encryption, then the onboarding for an organization is for everybody to use the chat app, which has the agent platform built into it. And then, of course, we just expand by making the VM of a Mic workstation actually happen to be a choir computer. That's another one of our planned things, which is convergent. But even before we do that, once we make Mic into a group chat, then we can put Mic onto the App Store. As I said, we need to rename it, but that's what makes it compelling as its own app, rather than just another GPT or Claude Code clone.

## The lead's reading (the first program only)

- **Two programs, and the second depends on the first.** This file's reading
  and the report it points to cover the first: post-quantum cryptography.
  The second (direct messages between Mike's users, as a protocol Choir
  computers can also speak, and its relation to the precommitment records
  between desks) is a separate research program with its own report; this
  file holds its words so they are kept in one place, and reads none of
  them.
- **"upgrade encryption of everything to post-quantum."** Everything is read
  as every place Choir and Mike use cryptography, not only encryption:
  key exchange, signatures, hashes and stored secrets. The report's
  inventory is from the code and the host configuration.
- **"see the news from the last week on this."** The owner names no item.
  Which news he means is a research question; the report says what was
  found and how sure the lead is that it is the item meant.
- **"i think we should use a hybrid system?"** A question, not a ruling. The
  report answers it per use (key exchange, our own signatures, stored data).
- **"idk what libraries we should use for this and how."** The report names a
  library for each need and says what is already on with no work.
- **"what decisions to be made."** The goal file draft lists them, each with
  options and a conservative default.
- **The first product use is group chat in the chat app "with encrypted
  hybrid post-quantum encryption", then the App Store.** So the report has a
  section and an appendix of its own on end-to-end messaging, written for
  the second program to read. "Hybrid" here is the owner's word for the
  product, which is firmer than the question above.
- **Research and design only.** Nothing is built, installed, signed up for,
  deployed or changed on any host by this program.

What the research found is in the report; this file holds only the words and
their reading.
