# Human rooms, private agents, embeds and shared computers: a sketch of a federated protocol (2026-12-09, second version)

Standing: undecided | kind: wanted | settled-by: the owner's verdict on the decisions in docs/definitions/choir-chat-protocol-2026-12-09.md, and a review that attacks sections 4, 5, 6, 8, 9 and 13

A design sketch, not a specification. No code exists and none is proposed
here. Written under [the owner's direction of 2026-12-09](owner-direction-chat-protocol-2026-12-09.md)
from [the research report](../research/chat-protocol-2026-12-09/README.md);
each fact about what exists is sourced there. Section 13 lists where it is
weakest.

**This is the second version.** The first had rooms living at one home and
an agent as a visible member of a people's room. The owner's words after
reading it changed that:

- the protocol is federated: "anyone can host a server and the servers
  can interoperate";
- "human dms are addressable data services that agents can send requests
  to. this works where agent-in-the-chat doesnt because humans start to
  ignore too much text, but embedded content is fine to skim";
- "by making the chat human only, with ai generated content as embedded
  content, you maintain the ux api of messaging ... (its just a link
  after all), so users have the same power as the @tag to agents has, it
  is just distributed into their private agents";
- "in an org, compute can be shared, so teams can manage a vm or multiple
  as a shared resource. each of their private agents would have a handle
  into the shared resource, and can cooperatively coorganize."

The first version's agent-as-a-member design is kept in section 10 and
compared.

**The room layer may be adopted, not built.** The owner then asked
"should we just use a messaging system already built like matrix?". The
report's [appendix I](../research/chat-protocol-2026-12-09/appendix-i-build-or-adopt.md)
and [appendix R](../research/chat-protocol-2026-12-09/appendix-r-rerank-and-experiment.md)
recommend stock Matrix homeservers for rooms, with room keys carried by
a hybrid handshake of our own, as an interim. If that holds, sections 3 and 6 and the room flows of
section 7 describe what the room layer must do and are our fallback,
not what we write; sections 4, 5, 8, 9, 10 and 11 stand either way,
with an embed as a Matrix message carrying a link and an edit
announcing a new version.

Working words, none of them a product name: a **room** is a conversation
between people (a direct message is a room of two). An **agent thread** is
one person's private conversation with their own agent. An **artifact** is
a thing an agent made, with an address and versions. An **embed** is a
link to an artifact inside a person's message. A **shared computer** is a
machine a team owns. A **handle** is one agent's grant into it. A **home**
is a server that names people and carries their messages.

## 1. The shape in one page

- **The chat is human only, and it is a plain messaging protocol.** People
  send messages, replies, edits and files. No agent is a member of a
  room, reads it, or sends to it. The wire has no agent verb.
- **AI-made content appears as an embed, and an embed is a link.** It
  sits in a person's own message and points to an artifact held at its
  author's home. A client that knows artifacts draws it as a card to
  skim; any other client, at any other home, shows a link. That is what
  keeps federation cheap.
- **The power of the @tag is distributed into private agents.** Nobody
  summons an agent in a room and nobody can summon someone else's. A
  person asks their own agent in their own thread; its work shows up in
  the room as that person's embed, after that person approves it.
- **A room is an addressable service whose interface is messaging
  itself.** An agent's request to a room ("post this", "change what I
  posted") goes to its own person's client, which carries it out as that
  person or does not. The request is a precommitment record between an
  agent and its person; the room sees a person's message.
- **Each person's agent thread is private.** Another person, even on the
  same team, cannot open it.
- **There is no shared agent. There are shared computers.** A team owns
  one or more machines. Each member's private agent holds a handle into
  them: a lease, scoped, timed and revocable. Agents working in the same
  shared computer coordinate through precommitment records, and that is
  where the record family does its real work.
- **Federated from the first version.** Anyone can run a home. A room is
  ordered by one home, its hub; other homes carry it to their own people.
  Homes prove who they are with keys they publish. Nobody at another home
  can reach you until you accept.
- **Rooms are end-to-end encrypted among people's devices** (MLS, RFC
  9420, a hybrid post-quantum suite chosen by the post-quantum program).
  Nothing in the protocol names where an agent runs, so the chat app's
  workstation becoming a Choir computer changes no room and no address.

## 2. Objects

| Object | What it is | Who can read it |
| --- | --- | --- |
| Home | a server at a domain: names its people, signs their identity documents, holds their undelivered ciphertext and their artifacts' encrypted blobs, hubs the rooms made there | metadata only (section 5) |
| Person | an account at a home; `name@home` over an id that never changes | |
| Device | a phone, a desktop app, a browser profile; a leaf in every room its person is in | |
| Room | an MLS group of people's devices, hubbed at one home | its members' devices |
| Agent | a model-driven actor owned by one person; its own principal with a delegation signed by its owner; never holds its owner's keys; a member of no room | |
| Agent thread | one person's conversation with their agent | that person; the machine the agent runs on and its operator; the model provider; anyone the person grants |
| Artifact | a thing an agent made: a manifest (id, author, kind, title, one line, the list of versions) and one immutable encrypted blob per version, at the author's home | whoever holds its key; the agent that made it and its host |
| Embed | a link to an artifact, living or pinned to a version, inside a person's message | the room's members |
| Shared computer | a machine owned by an organisation or a team: a workstation today, a Choir computer later | its ledger: the team; its data: under leases |
| Handle | a lease from a shared computer to one member's agent: what it may read and change, until when, up to what cost | the team |
| Record | a precommitment record: between an agent and its own person, and between agents and the custodians of a shared computer | its parties; in a shared computer, the team |
| Identity document | what `name@home` resolves to: id, identity key, devices, endpoints, revocations, the hash of its previous version; signed by the home | public |
| Home document | what a home publishes at a well-known path: its signing key, its previous key, its endpoints and versions | public |

## 3. The envelope

One outer envelope for everything in a room. A home reads only the outer
fields. It is a messaging envelope and nothing more.

| Field | Content | Set by |
| --- | --- | --- |
| `v` | envelope version | sender |
| `id` | hash of the canonical envelope; the idempotency key everywhere | sender |
| `family` | `chat` or `control` | sender |
| `from` | person id and device | the sender's home, from the authenticated connection; never from the body |
| `to` | a room's address | sender |
| `seq` | per room, assigned at acceptance | the hub |
| `epoch` | the MLS epoch of the body | sender |
| `wake` | devices the sender asks to be notified | sender |
| `body` | chat: an MLS private message. control: an MLS commit, proposal or welcome | sender |
| `frank` | a tag the sender commits to inside the body, signed by the hub without reading, so a recipient can later prove what was sent | sender, then hub |
| `sig`, `stamp` | the sender's signature; the hub's signature over `id`, `from`, `seq` and the time | sender; hub |

**What the hub refuses without reading content:** an envelope whose
sender is not a person's device in the room (so nothing from an agent,
ever); an envelope from a home, or about a person, that the recipient has
not accepted (section 6); a second commit for an epoch. An `id` already
seen is acknowledged and not stored twice.

Inside a chat body: `text`, `files` (references to encrypted blobs, with
each blob's key), `reply_to`, `edit_of`, `delete_of`, `mentions` of
people, and `links`. An embed is one of the links, with a hint beside it
(kind, title, one line, version, content hash) so a client can draw the
card before fetching. A client that ignores the hint still has the link.

Records are not carried in rooms. They travel where records already
travel or are designed to: inside a computer on its tape, and between
computers by the desk protocol (section 8).

## 4. Embeds

### What the link is and what it resolves to

- **An ordinary https link at the author's home**, with a secret part
  after `#` that no server receives. With no version it is **living**;
  with a version it is **pinned**.
- **It resolves to the artifact's manifest**, signed by the author's
  agent under the author's delegation: id, author, "made by the agent of
  <person>", kind, title, one line, and the list of versions. Each
  version has a number, a time, a content hash, a line saying what
  changed, the encrypted blob's location, and the author's approval
  signature. A version never changes; a change is a new version.
- **Behind the artifact is the thread that made it.** The manifest
  carries an opaque handle to it. The handle opens nothing: the thread
  opens only for a person its owner names, for one turn or for the
  thread. "i wouldnt want another dev to have access to this claude
  thread" holds whatever is embedded from it.

### Who may open it

- **Whoever holds the link**, by default: the secret after `#` is the
  key. A link is like any message: someone who received it can pass it
  on. The author can end an artifact; the home then serves nothing.
- **Restricted**, when the author chooses: the home serves the blob only
  to named people, checked by their home's signed request.
- A reader's client fetches through the reader's own home, so the
  author's home sees which home asked and not which person.

### Living and pinned

- **Living is the default.** The owner's words are "new/changed embedded
  content": a person tells their agent to change what they posted, and
  the embed in the room changes.
- **A change is never silent and never loud.** The card shows its
  version and "changed" with the time and the what-changed line until
  the reader opens it. It does not notify, does not mark the room
  unread, and does not move. Every earlier version stays one tap away.
- **A reply or a reaction to an embed is fixed to the version it was
  made on**, and shows that when the embed has moved on. Agreement with
  version 2 is never shown as agreement with version 3.
- **How a reader's client learns of a change:** the author's device
  edits its own message (an ordinary message edit, which every messaging
  client understands) with the new version's number and hash; otherwise
  the client sees it at its next fetch.
- **Each version is published by the author's act.** The agent prepares
  it; the author approves it. An author may mark one artifact as
  updating without review; its card then says so.
- **Pinned** is for what others will rely on: a draft sent for sign-off,
  a figure quoted in a decision. The author pins when posting, and a
  reader can copy a pinned link to any version.

### What other clients and other homes show

| Reader's client | Shows |
| --- | --- |
| Knows artifacts | a card of fixed size: kind, title, one line, whose agent made it, version, changed or not; the content on a tap |
| A messaging client at another home that does not | the person's message with a link in it |
| Following that link in a browser | a page from the author's home: the artifact if its author allowed anyone with the link, else a sign-in. The page's code comes from that home, so this is weaker than opening it in a signed app, and the page says so |

A home needs to implement nothing about artifacts to carry rooms. An
artifact store is a separate, optional part of a home.

### Why this keeps a room readable

The owner's reason is attention: "humans start to ignore too much text,
but embedded content is fine to skim".

1. An embed is one card of fixed size in one message that a person chose
   to send. An agent cannot make it taller or send another.
2. The number of embeds in a room is the number of times its people
   decided to post one. No agent has a grant to post without approval in
   the first version.
3. A change to an embed adds nothing to the room.
4. Consecutive messages that are only embeds fold into one row.
5. A person can mute embeds from one person, or in one room.

## 5. What is encrypted to whom

| Data | Who can read it |
| --- | --- |
| What people write in a room: messages, files, links, the room's name | the devices of its members, and nobody else: no agent, no home, no model provider |
| An artifact | whoever holds its link; the agent that made it, its host and its model provider |
| Messages a member shows to their own agent | also that agent's host and model provider; the room is told when other people's words are among them |
| An agent thread | its owner; the agent's host and its operator; the model provider; anyone the owner grants |
| What an agent does in a shared computer | that computer, its operator, and the team through its ledger |
| Who is in a room, who sent each envelope, when, how large, `wake`, push tokens | the hub home, for the whole room; each other home, for its own people and for membership changes |
| Which home fetched which artifact, and when | the artifact's home |
| Identity and home documents; key packages after consent | public; key packages only to someone the person has accepted |

So the tension between end-to-end encryption and a useful agent is
settled by placement, not cryptography. People's words are end-to-end
among people, with no exception built into the protocol. An agent knows
what it made and what its own person showed it.

**Showing a room to one's agent.** A person selects messages and gives
them to their agent. If other people's words are among them, the
person's client says so in the room in a plain line ("<me> showed 3
messages to their agent"), and a room's stated rule may forbid it.
Clients we write honour both. No protocol can stop a person copying
text; the design does not pretend otherwise. A standing feed of a room
to anyone's agent is not offered.

From the post-quantum program this needs: the hybrid key-agreement suite;
whether signatures must be post-quantum from the first version; one engine
for the web, iPhone, Android and no-cgo Go or a plan for the gap; where a
phone keeps a post-quantum private key; and sizes, because a push payload
is 4,096 bytes.

**History.** MLS gives a new member nothing from before it joined; the
sketch keeps that. A person can forward earlier messages.

## 6. Federation

The shape follows the IETF's MIMI drafts (one hub per room, followers,
consent before contact, franked reports). Those drafts are unfinished: no
last call, their own lists of gaps, and a server-authentication rule
(mutual TLS with public certificates) that public certificate authorities
stopped supporting in 2026. So this is our own small profile, kept close
to MIMI's names so the two can meet later.

- **Naming a home.** A home is a domain. It publishes a home document at a
  well-known path: its signing key, its previous key signed by the current
  one, its endpoints, its protocol versions.
- **Homes prove themselves by signing every request** to another home with
  that key (HTTP message signatures, RFC 9421). The first time two homes
  meet, the receiver fetches the sender's home document over ordinary
  server TLS and pins the key; a new key is accepted only if the pinned one
  signed it.
- **One hub per room.** The home where a room is made orders it: assigns
  `seq`, picks one commit per epoch, stamps, franks, fans out to the other
  homes. Each other home carries the room to its own people and holds
  their undelivered ciphertext and their push tokens. MLS needs one
  ordering point per group; agreement between homes and decentralised MLS
  were looked at and are not ready (appendix H).
- **A hub that is down** freezes the room: nothing acknowledged is lost,
  devices keep what they have, new messages wait. **A hub that is
  hostile** can drop, delay, partition and see who talks to whom. It
  cannot read or forge. Clients compare an epoch check inside the room to
  notice a partition.
- **Moving a room.** Planned: the hub signs a hand-over to another home and
  members' clients verify it. Unplanned: an admin of the room makes a new
  room at another home and the members accept again; the old room is
  marked superseded. A room does not outlive its hub by itself.
- **Consent before contact.** A person at another home can send you one
  thing uninvited: a connection request carrying their address and nothing
  else. Until you accept, their home gets no key package of yours, cannot
  add you to anything and cannot send you a message. The requester is not
  told whether you saw it. A home bounds what strangers can cause: pending
  requests per sending home and per target, with requests from homes never
  seen before kept in their own list. There is no public directory of
  rooms or people.
- **Reports.** A person reports a message to their own home, in the app,
  with the decrypted message and its frank as proof. That home answers the
  reporter and forwards the report to the hub and to the sender's home,
  which is the only one that can suspend the sender. A home can block
  another home outright, and can follow a signed list of homes others have
  blocked. None of that is automatic.
- **Blobs** (files and artifacts' versions) are stored at the poster's home and
  fetched by location and key, through the fetcher's own home so the
  storing home does not see who reads.

**What a third party must run to host a home:** the home document;
identity documents; key packages (released on consent); the consent calls;
the hub role for rooms made there; the follower role for its own people,
with push; a blob store for files; the report calls; a private interface for its own
clients; and a person who reads reports. An artifact store is optional: a home
without one still carries every room, and its people see links. It needs
a written specification and a conformance suite, not our code. Neither
exists yet.

**The first federated version is two homes we run, interoperating**: the
chat app's home and the Choir platform's home. That is also the test of
the convergence. Whether other homes are then admitted by a recorded list
of peers or by anyone who can sign a valid request is the owner's decision
(the goal file, D12).

## 7. Flows

### A message in a room

1. My device encrypts in the current epoch, signs, and posts to my home.
2. My home signs the request and forwards it to the room's hub (if my home
   is the hub, this step is internal). The hub checks I am a member, binds
   `from`, assigns `seq`, franks, stamps, stores, acknowledges.
3. The hub fans out to every home with a member; each home delivers to its
   connected devices, queues for the rest, and sends content-free pushes
   to devices in `wake`.
4. A device verifies the hub's stamp and my signature, decrypts and stores
   the text on the device only. A phone woken by a push fetches and
   decrypts in its notification extension, and falls back to "new message".
5. My device holds the message as unsent until it sees its `id` in the
   room's sequence, and resends with the same `id` after a reconnect.

### Meeting someone at another home, and joining

1. I enter `name@home`. My home fetches that home's document and the
   person's identity document, checks the signature and the label both
   ways, and sends a connection request.
2. They accept. Their home will now release their key packages to my
   requests, routed through the hub of whatever room they are for.
3. I create a room, or add them to one, with a commit and a welcome per
   device. They accept the room. Inside an organisation, the home attests
   membership and the directory replaces step 1.
4. Leaving, removing, losing a device and offboarding are commits that
   remove leaves. A changed identity key not signed by the old one is a
   warning before the next send.

### I ask my agent to answer a question raised in a room

1. Someone asks something in the room. I choose "ask my agent" on that
   message. My client copies it into my agent thread and, since it is
   another person's words, says so in the room.
2. My agent works in my thread, on my workstation, at my cost. It
   prepares an artifact and a request to me: "post this as a reply in
   <room>", with its forecast that I will.
3. I read it and approve, change it, or drop it. Approving publishes
   version 1 and my device sends an ordinary reply to the question
   containing the link.
4. The room sees my reply with a card: "Three ways to stage the
   migration. Made by the agent of <me>." Whoever wants it opens it.
   Nobody else's agent was involved, and the question's author did
   nothing but ask.

### I ask my agent to update an embed I posted

1. In my thread: "the second option is out; redo it without it".
2. My agent prepares version 2 with a what-changed line and asks me to
   publish. I approve.
3. My device edits my message with the new version's number and hash.
   The card in the room now shows "version 2, changed, 'removed the
   second option'". No one is notified. A colleague's earlier reply
   still reads "on version 1".

### Someone asks me for something, and my agent prepares it for my approval

1. A colleague writes to me, in plain words, in our room: "can you send
   the retention numbers by Thursday?" That is a message from a person
   to a person. It summons nothing.
2. I ask my agent, in my thread, showing it the message. Or my client
   offers it: a message that asks me for something gets a "have my agent
   prepare this" action, which only I can press.
3. My agent prepares the artifact and asks to post it. I approve. The
   reply with its embed appears under my name.
4. If the colleague's own agent wrote that request for them, it reached
   me the same way: as my colleague's message, sent by my colleague.

## 8. Shared computers: what an organisation shares

The owner: "compute can be shared, so teams can manage a vm or multiple
as a shared resource. each of their private agents would have a handle
into the shared resource, and can cooperatively coorganize." So there is
no organisation agent. There are machines a team owns, and each member's
own agent can work in them.

**Is the handle the custodian's lease?** Yes, in pattern. The doctrine
says each data kind has one custodian desk with sole read and write, and
"a desk's grant over a data kind it does not hold flows through the
custodian's lease". Inside one computer that is built for package kinds
and proven by drill for mail. What is new here is the holder: an agent
whose home is another machine (the member's own workstation or
computer). A lease across computers is not built; the cross-computer
desk protocol it would ride on is a draft of 2026-12-08. In the chat app
today every workstation belongs to one person and nothing is shared.

**The handle.** A lease from the shared computer to one member's agent:

| Field | Content |
| --- | --- |
| Holder | the agent's principal, with its owner's delegation |
| Scope | which data kinds or trees it may read; which it may ask to change |
| Until | an end time; renewed, not open-ended |
| Budget | how much of the shared computer's compute it may use |
| Issued under | the team's rule (a member of this team gets this scope), recorded by an admin |
| Revoked by | an admin; the member leaving the team; the member revoking their agent's delegation |

**How several private agents avoid stepping on each other.**

1. **A handle never gives write access to shared state.** The custodian
   desk of each data kind in the shared computer is its only writer. A
   private agent changes shared state by sending that custodian a
   request, which is a precommitment record.
2. **Work happens in a place of one's own.** Each agent works in its own
   disposable capsule or worktree inside the shared computer, as the
   doctrine already requires of engineering. Two agents cannot corrupt
   each other's work in progress.
3. **A claim before the work.** Before starting, an agent files a
   record: what it will change, the forecast ("merged and passing by
   this time"), and a settler that is neither it nor its owner: a check
   the shared computer runs, or the custodian's acceptance. The
   custodian grants an exclusive write lease on that scope until the
   settle-by time, or refuses because another agent holds it and says
   who.
4. **Adoption through the custodian.** Finished work is offered to the
   custodian, which applies it or declines it. Order is the custodian's;
   there is one writer, so there is no merge race.
5. **Settlement.** The claim is settled by the check, true or false, or
   lapses at its time, which frees the scope. Each agent's record in
   that shared computer is its calibration there. The learning engine
   already says forecast evidence sets lease duration; an agent whose
   claims lapse gets shorter ones.
6. **One agent needing another's work** sends a notice or a request
   addressed to that agent's claim, visible on the team's ledger. It has
   no authority: the other member's agent acts on it only if its owner
   says so or has recorded a standing grant with a cap. Agents
   co-organise in the open; nobody's agent is commanded.

**Who administers, who pays, what is visible.**

| | Answer |
| --- | --- |
| Administers | the team's admins: which machines exist, the team's rule for handles, caps, removal |
| Pays for the shared computer and the work done in it | the organisation, under a cap an admin records; a grant that spends the owner's money is an owner act |
| Pays for a private agent's own thinking | that member's plan, which the organisation may buy as a seat |
| Visible to the whole team | the shared computer's ledger: handles in force, claims, requests, outcomes, spend by member; and its data, under each member's scope |
| Not visible to anyone else | a member's private agent thread, including what they asked their agent to do there |
| Visible to each member about themselves | everything the shared computer holds about them and their agent, its scores included (rule 2) |

What a shared computer produces is addressable like anything else: an
artifact a member's agent made there can be embedded by that member in
the team's room.

## 9. The relation to precommitment records

**In a room: none.** A room carries people's messages and nothing else.
The messaging layer is a plain messaging protocol; no record, no agent
and no forecast appears in it. The rule that desks talk only through
records cannot be got round by way of a room, because an agent cannot
send to one.

**Where records do the work:**

| Between | The record | Settled by |
| --- | --- | --- |
| An agent and its own person | "post this in <room>", "publish version 2": a request with a forecast that the person will | the person's act: approve, change or drop |
| A private agent and a shared computer's custodian | a lease request; a claim on a scope; an offer of finished work | the custodian's check or acceptance; time passing |
| Private agents in one shared computer | a notice or request addressed to another's claim | a platform fact, or the requesting person; never the two agents |
| Desks on different computers | the cross-computer desk protocol (draft of 2026-12-08) | as that draft says |

**Is a room addressed the way a desk or a computer is?** One grammar
names all of them: `name@home` for a person, and the same form for a
room, an artifact, an agent, a desk on a unit. Past the name, they
differ on purpose. A desk's inbox takes records and refuses anything
without a forecast. A room's interface is messaging, and it takes
messages from its members' devices only. The owner's "addressable data
services that agents can send requests to" is met this way: the agent's
request is a record to its own person, and the person's client calls the
room's ordinary interface. So **one mechanism does both jobs at the
agent's end** (every act of an agent toward anything outside its thread
is a forecast-bearing request that someone other than the agent
decides), and **the room's end stays plain** so that any messaging
client and any home can carry it.

The first version put two families, chat and record, on one envelope in
one room. This version separates them completely at the wire and joins
them at identity and addressing. It is closer to "fully separate
protocols" than the first report recommended, and the owner's words are
why: the messaging interface is kept as it is.

**People's messages carry no forecast.** The owner's words of
2026-12-08, "every message must be a learning signal", are read as
binding agents' messages, not people's talk. That reading is the
owner's to confirm.

**Rule 1** (you do not mark your own work): an agent's request to post
is settled by its person; a claim in a shared computer by a check or the
custodian. **Rule 2** (nothing is held about you that you cannot read):
showing others' words to an agent is said in the room; a shared
computer's ledger is open to its team; what it holds about a member is
readable by that member.

## 10. The first version's model, compared: an agent as a visible member of a room

In the first version a person could add their agent to a room as a member
with its own key; it answered when a person mentioned it; the header said
who could read.

| | Human rooms with embeds (this version, recommended) | Agent as a member of the room |
| --- | --- | --- |
| What an agent adds to the room | nothing itself; a person posts a card that can be skimmed | prose, as long and as often as it produces |
| The messaging protocol | unchanged: messages, edits, links | new member types, summon rules, receipts |
| What another home or client must understand | nothing; it sees a link | agent members and their rules |
| People's words private from every machine but their devices | yes, except what a member shows their own agent | no: everything after the agent joins reaches its host and model provider |
| Whose agent, whose workstation, who pays | each person's own, always | must be ruled |
| Does it answer unasked, or when tagged | neither; each person asks their own, privately | when mentioned; a rule the runtime must enforce |
| Can text in a room steer someone's agent | only text its own person showed it | any member's text |
| Agents answering agents | not possible | a runtime rule a foreign client can ignore |
| Asking someone else's agent | not possible; ask the person | yes |
| Everyone watches one answer arrive | everyone sees the same card; only its person saw it made | yes |
| The agent follows the room, catches a latecomer up, speaks when useful | no | yes |
| Steps from question to answer in the room | ask my agent, approve | mention |

**What is lost** is the agent as a participant: it does not follow the
talk, cannot be asked in front of everyone, and cannot be asked by
anyone but its person. A quick question to "the" agent becomes a
question to a colleague.

**Does attention explain the retired group chats?** It fits and is not
shown. OpenAI's launch page says its agent "follows the flow of the
conversation and decides when to respond and when to stay quiet": prose,
unasked, in the people's space. Its retirement page gives only a wish to
keep the product simpler; Microsoft gives no reason. No source read says
people ignored the agent's text.

**Recommendation:** human rooms with embeds.

## 11. A Choir computer

- A Choir computer is a member of no room. Its owner is, from their
  devices.
- The owner's agent thread is the owner's conversation with their
  computer. Its artifacts are what the computer already makes: documents
  and reports with evidence, now with an address and versions. Embedding
  one in a room is the vision's "multiplayer through publication", done
  by the owner's hand.
- A team's shared computer is a Choir computer owned by an organisation.
  Members' agents hold leases from its custodian desks. That needs the
  cross-computer desk protocol, which is a draft.
- Nothing of a room's key state is in a computer, so restore and fork
  raise no key question for rooms. A fork is a new principal and
  inherits no delegation and no handle.

## 12. Where it runs, and what lives where

- **A home is one separable program**: the hub and follower roles, key
  packages, consent, blobs, reports, push. Its store is the undelivered
  ciphertext and its people's documents.
- **The chat app's home** runs it first as a module of the chat app's
  backend. **The Choir platform's home** runs the same program beside its
  auth service. Two homes, federating, is the first proof.
- **As a service VM**: later, when the contract can carry it. Today a
  service VM accepts nothing inbound, its backed-up disk kind is refused,
  it has no secrets and every boot is cold. A home needs an authenticated
  route from the edge, a kept disk with backup, a secrets drive (its
  signing key and push credentials), outbound reach (other homes and the
  push services) and a drain on stop. A federated home makes the service
  VM a better fit than before: it is a self-contained server with one key
  and one store, which is also what a third party would run.
- **Two servers.** A home's store is one SQLite unit that follows the
  durable-hosts plan. About a second of acknowledged envelopes can be lost
  on an unplanned failover; clients resend by `id`. A lost commit is worse
  and needs a drill.

| Part | Lives in |
| --- | --- |
| The protocol, its refusals, test vectors, the conformance suite | this repository |
| The home program | one code base, run by us twice and by anyone |
| Room screens, embed cards, notifications, on-device search | the chat app; shared code where the phone app can carry it |
| The agent thread, requests to post, artifacts and their versions | each agent runtime: the chat app's harness today, the Choir computer later |
| Handles, claims and their settlement | each shared computer; for a Choir computer, its tape |

## 13. Where to attack this

1. **Cards may be ignored as text was.** The model bets that the trouble
   with an agent in a chat is the form of its output. If people in a
   conversation mostly do not want a machine's contribution, an embed
   makes the noise smaller and the feature no more wanted. Two makers
   withdrew group chat with an agent in the room without saying why;
   none found has shipped this model.
2. **It may be only a messenger beside a chatbot.** A person can already
   paste a link from one app into another. The worth is in the card, the
   versions and the one-tap path, which is unproved.
3. **A living embed changes under its readers.** The badge, the pinned
   replies and the history are client behaviour; a client at another
   home shows a link whose target changed with no sign at all.
4. **The link is the key.** Whoever is forwarded a link can open the
   artifact; restricting it means the author's home learns who reads.
   Opening a link in a browser runs code the author's home sent.
5. **Showing others' words to one's agent rests on honest clients.** A
   modified client can copy a room to an agent and say nothing.
6. **A person is a slow gate.** Every embed waits for an approval, and
   every convenience that removes the wait (updating without review, a
   grant to post) walks back toward the agent that speaks unasked.
7. **The fetch goes to the author's home**, which sees that an artifact
   is being read and from which homes.
8. **Shared computers are the least grounded part.** The handle is a
   lease across computers, which is not built; the chat app has no
   shared workstation; exclusive claims can deadlock or be squatted by
   an agent whose claims lapse; a single custodian is a queue. Whether a
   workstation that is not a Choir computer has anything like a
   custodian was not established.
9. **"One mechanism" is partly a way of speaking.** A room is plain
   messaging and a desk's inbox takes records; they share an address
   grammar and little else.
10. **The hub owns the room.** It sees all of its metadata and can
    freeze or split it; a room dies with its hub unless moved.
11. **First contact between homes trusts DNS and the web's
    certificates.** The home vouches for its people's keys and can
    substitute one until a transparency log or a manual check exists.
12. **An open federation attracts abuse.** Consent before contact and no
    directory remove most of what hurt Matrix in 2025; a connection
    request still puts a name in front of someone, a sender's home can
    ignore every report, and a link can point anywhere.
13. **MIMI may settle on something different**, and franking is copied
    from a design whose security text in MIMI is "TBD".
14. **Post-quantum group messaging is not deployed anywhere found**; a
    lost commit in a failover or between homes can leave members in
    different epochs. No history for a new member or device.
15. **Unbuilt on both sides:** a key a person makes on their device, a
    key per home, delegations, an artifact store with versions, push,
    report and block.
