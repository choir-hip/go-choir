# Messages between people in the chat-agent app, as a protocol Choir computers also speak (research and design, 2026-12-09)

Read-only research and a design, under [the owner's direction of 2026-12-09](../../design/owner-direction-chat-protocol-2026-12-09.md).
Nothing was built, installed, signed up for or deployed. Thirteen researchers
each wrote one appendix from the two repositories and from primary sources
read that day; this page is the lead's synthesis, and where it differs from
an appendix it says so. A fact about the outside world is **verified** on
the source's own page that day unless marked **relayed** or **not found**; a
fact about our code is **built** only where the code was read. The
recommended shape is drawn in [the design sketch](../../design/room-protocol-sketch-2026-12-09.md);
the decisions are in [the draft goal file](../../definitions/choir-chat-protocol-2026-12-09.md).
The cryptography is the post-quantum program's (lane `pq-research`,
`docs/research/postquantum-2026-12-09/appendix-m-messaging.md`); this
report states what it needs and repeats that program's findings only where
the design turns on them.

"Mike" is the chat-agent app's present name; the owner will rename it and
this report proposes no name. "Room" is a working word for a conversation
between people: two people or more. "Home" is a working word for a server
that names people and carries their messages.

## The answer

**Second version, and a third change.** After the first version the owner
ruled that the protocol is federated ("anyone can host a server and the
servers can interoperate") and that the chat is "human only, with ai
generated content as embedded content". Items 1, 2, 3 and 5 changed;
sections 3, 4 and 5 were redone. The owner then asked "should we just
use a messaging system already built like matrix?" and "or atproto?".
[Appendix I](appendix-i-build-or-adopt.md) answers, and it changes the
recommendation for the room layer:

0. **Use stock Matrix homeservers for rooms, and carry room keys between
   devices with a hybrid handshake in the shape of Signal's PQXDH; do
   not write our own hub now.** With agents out of the room, what we
   were designing is a federated messaging protocol nobody else would
   speak, and Matrix is one that many already host, with the client
   library, report and block, and moderation written. Stock Matrix
   encryption is classical with no date, so the handshake is ours:
   written once in Matrix's own crypto library (Apache-2.0; web, iPhone,
   Android), with ML-KEM-768, tested against libsignal. libsignal itself
   is post-quantum but has no browser build and is AGPL-only. The
   post-quantum program accepts this as an interim only, with
   conditions: no classical fallback, so our encrypted rooms are
   readable only by our clients; an audit before the words
   "post-quantum" are used; MLS as the named exit. The transport half
   was run: two stock homeservers, a post-quantum prekey and a room key
   carried across their federation, in about one agent-hour. The
   handshake half was run too: ML-KEM-768 with X25519 on the published
   crypto library with no change to it, in a browser, carrying a real
   room key between the two homes, and an unmodified Matrix client in
   the room could not read the message. What remains is in the SDK's
   crypto layer above the library. The owner then ruled "Cheap
   groundwork only": the handshake now has a written specification,
   checks that fail closed, every identifier bound, an analysis that
   says what is argued and what is assumed, the standard's vectors run
   in the browser build, and a second implementation in Go that agrees
   byte for byte; no app work. [T] [U] SimpleX was then compared at
   the owner's request: it has shipped a hybrid post-quantum ratchet
   for direct chats, but its groups are not post-quantum, its relays do
   not talk to each other, it has no web client, one device per
   profile and no names; the recommendation stands. [V] The AT
   Protocol is not a messaging system. Items 2 and 10 and section 4
   stand as the fallback. [I] [R] [S]

1. **Recommended shape: human-only rooms, private agents, embeds, shared
   computers.** A room holds people only, is plain messaging, and is an
   end-to-end encrypted group (MLS, RFC 9420, hybrid post-quantum
   suite). No agent is a member, reads it or sends to it. Each person
   asks their own agent in a private thread; its work appears in a room
   as an embed, which is a link in that person's message to a versioned
   artifact, drawn as a card to skim. Nobody summons anyone else's
   agent. An organisation shares computers, not an agent: each member's
   agent holds a leased handle into them. [sketch]
2. **Federated from the first version.** A home is a server anyone can
   run. Each room is ordered by one home, its hub; other homes carry it to
   their own people. Homes prove themselves by signing requests with a key
   they publish. Nobody at another home can reach a person before that
   person accepts. The first proof is two homes we run, interoperating.
   [H] [sketch, section 6]
3. **The relation to precommitment records: separate at the wire,
   joined at identity and addressing.** A room carries no record. Records
   work where agents act: an agent's request to its own person to post
   or update an embed, and above all between private agents and the
   custodians of a shared computer (lease, claim, adoption, settlement).
   A room cannot become a way round the rule that desks talk only
   through records, because an agent cannot send to one. [D] [sketch,
   sections 8 and 9]
4. **The desk-to-desk protocol across computers does not exist yet.** It is
   a draft of 2026-12-08 awaiting the owner's verdict. Inside one computer
   the rule is real: the reducer refuses a request without a probability
   and a settlement. The nearest thing built across computers is a
   computer pulling op-ed notices from the platform once a minute. [D]
5. **End-to-end encryption against a useful agent is settled by
   placement, not by cryptography.** People's words are end-to-end among
   people, with no exception in the protocol. An agent knows what it
   made and what its own person showed it; the room is told when other
   people's words are shown. An artifact is readable by whoever holds
   its link. A modified client can show a room to an agent without
   saying so; no protocol stops copying. [sketch, sections 4 and 5]
6. **A chat server as another service VM: not yet, and not first; but a
   federated home fits the service VM better than the first design did.**
   The contract as built accepts nothing inbound, refuses its backed-up
   disk kind, has no secrets and boots cold; only a probe is deployed. A
   home is one separable program with one key and one store. It runs
   first inside the chat app's backend and beside the platform's auth
   service, and moves to a service VM when the contract gains five things.
   [C]
7. **Both large chatbot makers tried group chat with an agent in the room
   and withdrew it this year** (ChatGPT from 2026-07-09; consumer Copilot
   on 2026-08-18). OpenAI says only that it wants a simpler product;
   Microsoft says nothing. The owner's explanation, that people stop
   reading an agent's text, fits what is public and is not shown by it.
   Nobody found has shipped human-only rooms with embeds. [A2]
8. **The chat app's shared threads are the agent-in-the-room model, with
   three defects**: every message summons the agent, the sender's
   connectors are loaded into a shared turn, and code runs in the
   starter's workstation. They are reasons the room has no agent in it. [B]
9. **The phone app cannot be an end-to-end client as it is**: it loads its
   code from the server at each launch. The same shell is the main App
   Store risk. [G] [the post-quantum program's appendix M]
10. **Nothing post-quantum is ready-made for groups, and no federation
    standard is finished.** The MLS post-quantum suites are an IETF draft
    under evaluation. MIMI, the IETF's federation of MLS rooms, is the
    right shape and is unfinished: no last call, its own list of gaps, and
    a server-authentication rule public certificate authorities stopped
    supporting in 2026. [A1] [H] [appendix M]
11. **Neither repository has a person's messaging key, a device as a
    first-class thing, a handle, a key per home, push, report or block.**
    The two account systems are unrelated in code. [E] [C] [G]

## 1. What exists today

| Thing | In the chat app | In Choir | Mark |
| --- | --- | --- | --- |
| Several people in one conversation | shared threads: grants by email, an author on each message, one agent turn at a time | no | built [B] |
| A message that does not summon the agent | only a note command, refused while a turn runs | not applicable | built [B] |
| Organisations, roles, invitations with consent | yes (admin and member; email invitations, 14 days) | no | built [E] |
| Handle, directory, public profile | no (email only) | a numbered public address per account | built [E] |
| A person's or device's messaging key | no | no; the passkey-wrapped root key is made and seen by the server | built [E] |
| A computer's own identity key | not applicable | designed 2026-10-15, not in code | [E] |
| Live delivery between people | no (a stream per agent turn, held in one process) | a websocket through the proxy to a computer | built [B][C] |
| Push notifications | none | none | not found [C][G] |
| Report, block, moderation | none | none | not found [G] |
| Records between desks | not applicable | inside one computer; across computers a draft only | built / designed [D] |
| A service VM | a planned tenant | contract and supervisor built; a probe deployed | [C] |
| A message from outside reaching a desk | not applicable | mail: held on the host, read by a desk one message at a time under a lease; nothing wakes a desk on arrival | built [D] |

## 2. Prior art in one table

| System | What it gets right | What it costs | Fit |
| --- | --- | --- | --- |
| MLS (RFC 9420) | forward secrecy and recovery after compromise for groups; a standard; run by Wire for all messaging, by Discord for calls, by RCS between iPhone and Android | we run the delivery service and vouch for keys; history, search, multi-device and push are ours to build; post-quantum suites are a draft | the recommended base for rooms |
| Signal's protocol | post-quantum session set-up and ratchet already deployed; key transparency shipped 2026-08 | its library is AGPL and "unsupported" outside Signal; no bot interface; no Go version | adopt ideas, not code |
| MIMI (IETF drafts) | federation of MLS rooms: one hub per room, followers, consent, franked reports | unfinished: protocol draft 07, no last call, its server authentication no longer obtainable | follow the shape with our own profile [H] |
| Matrix | federation deployed for years; mature servers under two licences; a production client library; report, block and moderation in the specification | classical encryption with no post-quantum date; no MLS; a security cadence to keep up with; a thinly funded steward | **now the recommended room layer, on one condition** [I] |
| XMPP | cheap servers | group encryption experimental, push specification deferred, no post-quantum | no |
| Slack and Discord | one writer per channel gives a total order cheaply; bots as first-class members with scoped reading | no end-to-end text; their scale designs answer a scale we do not have | copy the ordering rule and the scoped bot |
| Zulip | topics: a small named unit of conversation; 1 CPU and 2 GB for under 100 people | people must name conversations | a later unit for agent work |
| ActivityPub, Nostr, AT Protocol | identity ideas (a stable id under a checked label); MLS over each is in progress by others | none is a chat protocol with ordering today | borrow the identity shape |
| A2A 1.0 | separates a stateful Task from a Message, and says messages "SHOULD NOT be used to deliver task outputs" | no notion of a forecast or an outcome | supports keeping records and chat apart |
| Chatbots with human chat | Claude in Slack: one shared agent per channel, admin spend caps, channel-scoped memory; ChatGPT: the asker's quota paid, private memory kept out | the two native attempts were retired | the patterns for who pays and what the agent sees |

Detail, quotations and URLs: [A1](appendix-a1-encrypted-messaging.md),
[A2](appendix-a2-server-social-agents.md).

**On the owner's observation** ("its kinda bizarre that chatbots dont also
function as chat apps"): it holds, and the year's evidence is that two
makers built it and took it away without saying why. The honest reading is
that the idea is unproved, not that it is wrong. Both retired products put the agent in the group, writing prose. The
owner's second direction takes it out and shows its work as embeds
people post; that model is untried by anyone found, which is a risk and
an opening.

## 3. The product

The owner named the problem with a group chat that has agents in it
("whose users agent? ... which workstation are you in ... does it respond
on its own or do you @tag it?") and then answered it, in words quoted in
full in [the direction file](../../design/owner-direction-chat-protocol-2026-12-09.md):
human conversations and agent threads are separate; "human dms are
addressable data services that agents can send requests to"; the chat is
"human only, with ai generated content as embedded content", which is
"just a link after all"; the power of the @tag "is just distributed into
their private agents"; and in an organisation "compute can be shared ...
each of their private agents would have a handle into the shared
resource". This section works that out and compares it with the first
version's. The mechanics are in the sketch, sections 4, 7, 8 and 10.

### Human rooms with embeds (recommended)

- **Rooms are for people, and they are plain messaging.** Messages,
  replies, edits, files. No agent is a member, reads a room or sends to
  one. "you maintain the ux api of messaging."
- **Each person has their own agent thread.** Private: another person,
  even on the same team, cannot open it. It runs on that person's
  workstation and that person pays.
- **An embed is a link in a person's message** to an artifact their
  agent made: a manifest and immutable versions at the author's home,
  encrypted, the key in the part of the link no server sees. A client
  that knows artifacts shows a card to skim (kind, title, one line,
  whose agent, version); any other client or home shows a link, which is
  what makes interoperation cheap.
- **Who may open it:** whoever holds the link, by default; named people
  only, if the author restricts it. The thread behind it opens only for
  someone its owner names.
- **Living by default, pinned by choice.** The author tells their agent
  to change it and approves the new version; the card shows "changed",
  when, and what changed, without notifying anyone or moving; earlier
  versions stay a tap away; a reply stays attached to the version it
  answered. A pinned link names one version, for what others rely on.
- **The @tag, distributed.** A person asks their own agent, in their own
  thread; the work appears in the room as their embed once they approve
  it. Nobody can summon someone else's agent: you ask the person.

**Three flows.** *I ask my agent to answer a question raised in a room:*
I choose "ask my agent" on the message (the room is told another
person's words were shown); my agent prepares an artifact and asks me to
post it; I approve; my reply appears with a card. *I ask it to update an
embed I posted:* I say what to change in my thread; it prepares version
2; I approve; the card changes in place. *Someone asks me for something:*
they write to me in plain words; I have my agent prepare it; it comes to
me for approval; it goes out under my name. [sketch, section 7]

**The owner's questions, answered.**

| Question | Answer |
| --- | --- |
| Whose agent? | Each person's own, always. |
| Which workstation? | That person's; or a shared computer their agent holds a handle into. |
| Who pays? | The person for their agent's thinking; the organisation for its shared computers, under a cap an admin records. |
| Does it respond on its own or when tagged? | Neither: it is not in the room. Its person asks it privately and posts what it made. |
| What are the rules for a shared agent? | There is none. Compute is shared, not the agent. |
| Who answers for what an agent wrote? | The person who posted it. |

### An organisation: shared computers, not a shared agent

A team owns one or more machines (workstations today, Choir computers
later). Each member's private agent holds a **handle** into them.

- **The handle is the doctrine's custodian lease** with a new holder.
  The doctrine: "a desk's grant over a data kind it does not hold flows
  through the custodian's lease". That is built inside one computer for
  package kinds and proven by drill for mail. Held by an agent whose
  home is another machine, it is not built, and it would ride on the
  cross-computer desk protocol, which is a draft. The chat app has no
  shared workstation today. [D] [sketch, section 8]
- **A handle carries** a scope (what it may read, what it may ask to
  change), an end time, a compute budget, the team rule it was issued
  under, and who can revoke it.
- **Agents do not step on each other because** a handle never writes
  shared state (each data kind's custodian is its only writer); each
  agent works in its own capsule; before working it files a claim with a
  forecast and gets an exclusive lease on that scope until its
  settle-by time, or is told who holds it; finished work is adopted by
  the custodian; the claim is settled by a check the agent cannot write;
  and an agent whose claims lapse gets shorter leases. This is where the
  precommitment-record family does real work between agents.
- **One agent needing another's work** files a request against that
  agent's claim on the team's ledger. It commands nothing: the other
  member decides.
- **Admins** set which machines exist, the rule for handles and the
  caps. **The organisation pays** for the shared computers. **The team
  sees** the ledger: handles, claims, requests, outcomes, spend by
  member. **Nobody sees** another member's private thread.

### Compared with an agent as a visible member of the room (the first version)

| | Human rooms with embeds | Agent in the room |
| --- | --- | --- |
| What an agent adds to the room | nothing itself; a person posts a card that can be skimmed | prose, as long and as often as it produces |
| The messaging protocol; what another home must understand | unchanged; nothing | agent members, summon rules, receipts |
| People's words private from every machine but their devices | yes, except what a member shows their own agent | no, from the moment an agent joins |
| Rules needed for whose agent, which workstation, who pays, when it speaks | none | all four, enforced by each runtime |
| Text in a room can steer someone's agent | only what its own person showed it | any member's text |
| Asking an agent in front of everyone; asking someone else's | no | yes |
| The agent follows the talk, catches a latecomer up | no | yes |
| Evidence that people want it | none found shipped | shipped twice and withdrawn; lives on inside Slack |

**What is lost:** the agent as a participant. It does not follow the
talk, cannot be asked in front of everyone or by anyone but its person,
and a quick question to "the" agent becomes a question to a colleague.

**Recommendation: human rooms with embeds.** It keeps a room readable,
which is the owner's reason; leaves the messaging protocol plain, which
makes federation and other clients cheap; makes people's words private
in fact; removes every rule the first version had to enforce in each
runtime; and closes the path from other people's text into an agent.

**Does attention explain the retired group chats?** It fits and is not
shown. OpenAI's launch page says its agent "follows the flow of the
conversation and decides when to respond and when to stay quiet", which
is prose, unasked, in the people's space. Its retirement page says only
that it wants to keep the product simpler; Microsoft gives no reason. No
source read says people ignored the agent's text. [A2]

**The strongest objection.** It may be a messenger beside a chatbot with
a nicer paste. The model bets that what failed elsewhere was the form of
the agent's output, not people's wish for a machine's contribution in a
conversation at all; nobody has shipped it and nothing public tests the
bet. A person can already paste a link between two apps, so the worth
rests on the card, the versions and the one-tap path. And each
convenience that would make it feel alive (updates without review, a
grant to post) walks back toward the agent that speaks unasked.

### The rest of the product

- **The lead scenario is the organisation**: an admin creates it and
  invites people; each person installs the app, accepts, sets up their
  device key, and lands in the organisation's first room and in their own
  agent thread. [G, section 4]
- **The chat app's present shared threads** stay as they are, a thing of
  the old model, until rooms exist; they are not grown. Taking the
  sender's connectors out of a shared turn is still worth doing at once.
  [B]
- **Notifications carry no text.** The phone fetches and decrypts. Search
  is on the device. [A1][G]
- **Deleting:** leave a room; delete your own message for everyone
  (honoured by clients); end an artifact; nothing claims more than it
  does. No retention rule or legal hold exists, so rooms cannot be sold
  as legal-grade record keeping. [B][G]
- **People at other homes** can be reached from the first version, since
  the protocol is federated, but only after they accept a connection
  request that carries an address and no text. Block and report ship with
  it. [H]

**The smallest App-Store-worthy group chat.** Accounts with an
Apple-acceptable sign-in and real account deletion; organisations and
accepted invitations; direct messages and small groups between people,
live, with unread counts, replies, mentions and small files; push that
shows text only after the phone decrypts it; each person's own agent
thread; embeds, with the card, versions and approval; showing messages
to one's agent with the room told; report on a message, a person and an
embed, reaching a named person; block; mute; leave; remove; terms and a
privacy policy; consent before a person's own text goes to a model
provider; export-compliance answers; two demo accounts in one
organisation for the reviewer. Not needed: calls, public rooms, a
directory, shared computers, third-party homes, or Choir computers.
[G, section 5]

## 4. Architecture

The first version compared four places for a room to live and chose one
home with a thin delivery service. The owner's requirement that the
protocol be federated replaces that question with another: how do many
homes carry one encrypted room. [H]

**What federation means with MLS.** MLS needs the group to agree on one
commit per epoch, so something must order commits.

| Who orders a room | Cost | Verdict |
| --- | --- | --- |
| One home, the room's hub (MIMI's choice) | the hub sees the room's metadata and can freeze or split it; a room does not outlive its hub unless moved | recommended |
| Agreement between the homes | leader election, liveness rules; nothing deployed was found | later, if rooms must survive any one home |
| No orderer (decentralised MLS) | weaker forward secrecy, forks; the draft expired 2026-04-23 and calls itself "still not as safe" | no |

**The parts of a federation, and what we take.**

| Part | Recommended | From |
| --- | --- | --- |
| Address | `name@home`; the home is a domain publishing a signed home document at a well-known path | MIMI's directory; Matrix |
| Homes authenticating each other | every request signed with the home's published key (RFC 9421); key pinned at first contact, rotated only under the old key's signature | Matrix and Mastodon. Not MIMI draft-07's mutual TLS: Let's Encrypt retired client-authentication certificates on 2026-07-08 |
| Delivery | the hub orders and fans out to follower homes; each follower holds its own people's ciphertext and push tokens | MIMI |
| Key packages | served by a person's own home, only after that person's consent, claimed through the hub | MIMI |
| Consent | one uninvited thing may cross: a connection request with an address and no text; the sender is not told whether it was seen | MIMI; WhatsApp's "who can add me" |
| Moving a room | planned: a signed hand-over; unplanned: a new room the members accept | MIMI's unfinished portability draft |
| Reports under encryption | the hub franks each message unread; a reporter reveals the message and its frank to their own home, which forwards to the hub and the sender's home | MIMI, from Meta's design; needs its own review |
| Blocking | a person blocks a person or a home; a home blocks a home; signed lists of blocked homes that a home may follow | Mastodon, Matrix |
| Discovery | none: no directory of rooms or people | Matrix's stated regret |

**What others learned.** Matrix had to issue a new room version in 2025
because a hostile home could reset a room's state through its
many-writer merge, and suffered floods of illegal images into public,
discoverable rooms while attackers loaded servers with federation
traffic; its foundation says it regrets the open room directory. Every
federation that stayed open ended with the same minimum: a server
identity that is proved, consent or blocking per recipient, a way to
block a whole server, and reports that reach whoever can act on the
sender. A room ordered by one hub, joinable only by consent, with no
directory, avoids most of that by construction, and pays in the hub's
power over its rooms. WhatsApp's interoperability in the EU, opened to
group chats on 2026-12-04 with one partner, uses a contract, signed
identity and opt-in. [H]

**MIMI.** The only standards effort aimed at this shape. Protocol draft 07
(2026-11-02); not in last call; its own text lists what it lacks
(invitation flows, identifier syntax, a threat model); spam is outside its
charter; one small provider implementation and no interoperability report
were found. Recommendation: follow its shape and endpoint names with our
own small profile, claim no conformance, do not wait.

**The smallest federated first version:** two homes we run, the chat
app's and the Choir platform's, interoperating: home documents, signed
requests, consent both ways, one direct room and one group across the two,
a hub taken down to show the freeze and the move, a franked report routed
to both homes, a home block that blocks, and a written conformance suite.
Whether third-party homes then join by a recorded list of peers or by
anyone who can sign a valid request is the owner's decision; the
recommended default is open, with bounds on what a stranger's home can
cause, because the operating contract allows those bounds and refuses an
allowlist that gates a feature. [H, section 3]

**What a third party must run** is listed in the sketch, section 6. It is
a specification and a conformance suite away from true; neither exists.

**Where a home runs.**

| | As a service VM | Inside the chat app's backend, and beside the platform's auth service | In each person's computer | On a tape or in the object graph |
| --- | --- | --- | --- | --- |
| Fit | the natural end: a self-contained server with one key and one store, the same thing a third party runs | where it can run today | a person's computer as their own home is what federation makes possible later; computers sleep after ten idle minutes, so a relay is needed anyway | refused: a tape has one writer and a room has many |
| Blocked by | five contract changes, each red | push code and a home key, which nothing has | cost: chat would wake computers | |

**What the service VM contract must gain:** an authenticated route from
the edge to the service; a kept disk with backup and a place in the
durable-hosts plan; a secrets drive (the home's signing key and push
credentials) with rotation; outbound reach to other homes and to the push
services; a drain on stop. Also a rule that memory pressure does not stop
it first, and a placement. None is built. [C]

**Two servers.** A home's store is one SQLite unit replicated to a
follower and promoted by a person, as the durable-hosts plan has it.
About a second of acknowledged messages can be lost on an unplanned
failover; clients resend by message id. A lost commit is worse and needs
its own drill. [C]

**Build or adopt.** Everything above in this section describes the room
layer we would build. The owner then asked whether to use one already
built. [Appendix I](appendix-i-build-or-adopt.md) answers: adopt Matrix
for the room layer, if hybrid key agreement can be carried inside it and
the post-quantum program accepts that; otherwise build as above,
starting from a study of Air. This section then stands as the fallback
and as the list of what a room layer must do: one orderer, proved
homes, consent before contact, reports that reach someone, no directory.
Matrix meets the second, fourth and fifth by specification, the third by
invite blocking and a closed federation list, and replaces the first
with its own merge of many writers, repaired in 2025.

**Convergence.** Nothing in the envelope or the identities names where an
agent runs. The agent thread is the person's conversation with whatever
runs their agent: the chat app's workstation now, a Choir computer later
("agent has computer, or with choir, computer has agent"). An agent is
never a member of a room, so when it moves, no room changes; its
delegation names the same principal. The two-home proof is also the convergence test: a
person at the chat app's home and a person at the platform's home in one
room.

## 5. The relation to precommitment records

**What a record is and guarantees today (built, inside one computer):** a
typed object on the computer's tape, addressed to a desk's inbox, which
wakes that desk. A request (Cast, Ask, Escalate, Feed, Decline) is refused
by the reducer without a probability and a settlement; who wrote it is
stamped by the host, not claimed. Custody is one custodian per data kind,
enforced for package kinds and only counted for built-in ones; a
non-custodian reads under a lease. Not guaranteed: that the settler is
someone other than the recipient (allowed today), that every forecast is
ever scored (several are not, the lease request's among them), a
signature (records carry none). The system map's own list says "desks
talk only through records" does not fully hold. [D]

**Across computers (designed, 2026-12-08, undecided):** the same record,
addressed `desk@unit`, carried by a mailbox on the platform that the
recipient empties itself, which refuses an envelope with no probability, no
settler other than its sender, or no settle-by time. It rests on the
owner's words that day: "every message must be a learning signal" and
"this is how users agents would interact as well".

**What a chat message is:** free text from a person to many readers, with
edits and deletions, wanted private, owing nothing.

**The answer: separate at the wire, joined at identity and addressing.**
The first version recommended two families on one envelope in one room.
The owner's words since ("you maintain the ux api of messaging") move
the answer: a room carries people's messages and nothing else. No
record, no agent and no forecast appears in the messaging protocol.
Records do their work in three other places:

| Between | The record | Settled by |
| --- | --- | --- |
| An agent and its own person | "post this in this room", "publish version 2", with a forecast that the person will | the person's act |
| A private agent and a shared computer's custodian | a lease request, a claim on a scope, an offer of finished work | the custodian's check or acceptance; time passing |
| Private agents in one shared computer | a notice or request against another's claim | a platform fact or the requesting person; never the two agents |

**Is a room addressed the way a desk or a computer is?** One grammar
names all of them (`name@home` for a person; the same form for a room,
an artifact, an agent, a desk on a unit). Past the name they differ on
purpose. A desk's inbox takes records and refuses one without a
forecast. A room's interface is messaging and takes messages from its
members' devices only. "Addressable data services that agents can send
requests to" is met like this: the agent's request is a record to its
own person, and the person's client calls the room's ordinary interface
as that person. One mechanism does both jobs at the agent's end (every
act of an agent toward anything outside its thread is a forecast-bearing
request that someone other than the agent decides); the room's end stays
plain so any client and any home can carry it. [sketch, section 9]

| | Chat as an untyped record kind | Plain messaging for people; records between agents, their people and shared computers (recommended) | Two families in one room (the first version) |
| --- | --- | --- | --- |
| "Desks talk only through records" | broken by construction | cannot be got round by a room: an agent cannot send to one | kept by runtime rules a foreign runtime can ignore |
| Learning | a promise in a message is invisible | every act of an agent toward the outside has a forecast and a settler | an agent's reply carries a forecast that is seldom settled |
| End-to-end encryption | no | people's words, completely | only until an agent joins |
| What another home must implement | the record protocol | messaging | both |
| The desk protocol lock (20.0.0) | a major bump | none for rooms; the shared computer's leases are the desk protocol's own business | at most a minor one |

**The strongest argument against.** This is nearly the "fully separate"
option the first report argued against: desks and people's rooms now
share an address grammar and little else, so "a protocol Choir computers
also speak" is true of a computer's owner and of its artifacts, not of
its desks. The record between an agent and its own person may teach
little (people approve most things). And the place records matter most,
the shared computer, is the least built: a lease held from another
machine does not exist.

**It would change if** the owner reads "every message must be a learning
signal" to bind people's messages too (then rooms as designed are
refused); or wants an agent present in a room after all (then the first
version's runtime rules return for that room).

**The engine's two rules.** Rule 1: an agent's request to post is
settled by its person; a claim in a shared computer by a check or the
custodian. Rule 2: showing others' words to an agent is said in the
room; a shared computer's ledger is open to its team, and what it holds
about a member is readable by that member. [D, section 6]

## 6. Identity

One grammar, `name@home`, over typed ids that never change (person, device,
organisation, computer, agent, room); the label is checked from both
sides. A home vouches for its people's keys. A person's identity key is
made on their device. A device is a member. An agent is its own principal
with a delegation its owner signs: scoped, expiring, revocable, and never
the owner's own keys. First contact is trusted and pinned, and a changed
key is a warning; a transparency log is left room for, not built (the IETF
protocol for it is still a draft). A home has its own signing key, published in its home document, and
signs its requests to other homes with it. A room is ordered by one home,
its hub, and has members from any. The two account systems meet as two
homes, each fetching the other's signed documents, not through a shared
identity service. A
restored computer is a member of no room and so rejoins nothing; its agent's delegation is re-signed by its owner, because restoring old
group-key state would reuse keys. [E]

## 7. The App Store

From Apple's guidelines as updated 2026-10-16 and Google's policy pages,
read 2026-12-09. Not legal advice. [G]

| Requirement | Source | In the chat app today |
| --- | --- | --- |
| Filtering, report with timely response, block, published contact | Apple 1.2; Google's content policy also asks for report and block inside the app, and a report path for AI output | none of the first three |
| More than a repackaged website | Apple 4.2 | the phone app is a shell over the hosted site |
| Not indistinguishable from what is widely available | Apple 4.3(b) | group chat is the distinguishing feature |
| An equivalent private sign-in beside Google's | Apple 4.8 | email and Google only |
| Account deletion in the app; a web path for Google | Apple 5.1.1(v) | in the app, but the "permanently" wording is untrue today |
| Disclosure and explicit permission before sharing data with third-party AI | Apple 5.1.2(i) | not found as a consent screen |
| In-app purchase for individual paid plans; organisation seats sold directly to organisations are the exception | Apple 3.1.1, 3.1.3(c) | no billing code at all |
| Demo accounts | Apple 2.1 | a group chat needs two in one organisation |
| Export compliance | Apple's documentation; 15 CFR 740.17 | no declaration key; shipping our own post-quantum code is not "limited to the operating system"; a yearly self-classification report may apply; a lawyer decides |
| Push | payload 4,096 bytes; a decrypting extension has about 30 seconds | no push code |
| Privacy label and age rating | Apple's definitions | messages are declared whether or not they are encrypted |

Regional: the EU's interoperability duty binds only designated
gatekeepers (**verified**). The EU child-abuse regulation's rules on
detection in private messages were still open in the latest Council note
read, of 2026-09-18; later events are **relayed** only.

**With human-only rooms** moderation is simpler: everything in a room is
a person's message, an embed included, so report, block and removal act
on people; an embed carries its own report action
because Google asks for one on AI output. Under end-to-end encryption a
report is the reporter revealing the message with the hub's frank. Two
points need the lawyer: a member showing other people's messages to their
own agent sends those people's words to a model provider without their
permission (the room is told, and a room policy can forbid it; whether
that meets Apple 5.1.2(i) is not ours to say), and reports about a person
at another home are forwarded to an operator who is not us.

**The rename** is the owner's decision. What it touches: the iPhone bundle
identifier and Android application id, the URL scheme, the server name the
shipped app is pinned to, sign-in provider registrations, 65 environment
variable names, service names in the infrastructure, and about 950 files
of prose. Nothing is yet bound to push or to associated domains, so a
rename before the first store record is cheap; after it, the identifiers
are permanent. Protocol labels inside the encryption must never contain
the product's name. [G, section 3]

## 8. What this needs from the post-quantum program

1. The hybrid key-agreement suite for groups, and whether to follow the
   IETF draft's numbers before they are registered.
2. Whether signatures must be post-quantum from the first version. Most
   hybrid suites in the draft keep classical signatures; that program
   reports the news of the week as a possible weakening of 256-bit elliptic
   curves, unconfirmed, which bears on exactly this.
3. One engine for the web, iPhone, Android and no-cgo Go, or a stated plan
   for the gap. That program's pick is MLS with one Rust engine and a WASM
   side process for Go.
4. Where a phone keeps a post-quantum private key.
5. Sizes on the push path, and the export position. A lawyer is needed.

Its messaging appendix was read on 2026-12-09 and its recommendation (MLS
with a hybrid suite, the engine shipped inside the signed app) agrees with
this design.

## 9. Order of work, if the owner accepts the shape

| Station | What | Class |
| --- | --- | --- |
| R0 | this report, the sketch, the decisions | green |
| R1 | the owner's rulings; the name; a lawyer on export, on retention, and on a member showing others' messages to a model provider | none |
| R2 | take the sender's connectors out of today's shared turns | in the chat app |
| R2a | the deciding experiments of appendix R. Done once in scratch: two stock homeservers federating, a post-quantum prekey and a room key carried between them. Done too ([appendix S](appendix-s-hybrid-handshake-experiment.md)): the hybrid handshake on Matrix's own crypto library, in its web build, with a real room key, and a stock client shut out. Next: the same in the SDK's crypto layer, then the client inside the signed app | yellow; hours |
| R3 | the engine spike: one post-quantum MLS group across web, iPhone, Android and Go, on paper first, then measured | proposal, then yellow |
| R4 | the protocol written down with test vectors: envelope, families, the refusals, the home-to-home calls, a conformance suite | green, then yellow |
| R5 | identity: keys made on the device, identity documents, devices, a key per home, the home document | red |
| R6 | one home: rooms of people, the chat client and its encryption inside the signed app, push | red |
| R7 | the safety minimum: consent before contact, report with a frank, block, mute, remove, terms, privacy policy, a named person who reads reports | orange |
| R8 | the second home, federating with the first: signed requests, hub and follower, the freeze and the move | red |
| R9 | embeds: the artifact store, versions and approval, the card, living and pinned links, the plain-link fallback; showing messages to one's agent with the room told | orange |
| R10 | the organisation flow: invitation link, first room, offboarding | orange |
| R11 | the store submission | none |
| R12 | shared computers: handles as leases held from another machine, claims, adoption through the custodian, the team's ledger, caps | red; waits on the owner's verdict on the 2026-12-08 draft |
| Later | a Choir computer as the place an agent thread runs; third-party homes; an organisation's agent; a home as a service VM; a transparency log; rooms that survive their hub | |

If Matrix is adopted, R3, R4, most of R5, and R8 fall away or shrink to
configuration, and R6 becomes a client on Matrix's library. R2 and R3 can start at once and need no ruling. R3 is the largest
unknown. R6 to R11 put no agent on the wire at all, which is why a store
submission no longer waits on the hardest agent questions.

## 10. Not found, unverified, and not read

- **Why** OpenAI and Microsoft retired group chat: not public.
- Any production use of post-quantum MLS; any audit of the MLS libraries
  considered.
- Memory and disk for one small chat server per person: no vendor figure.
- Per-message cost on any of our substrates: not measured.
- Whether the op-ed pull runs in production; whether the probe service's
  proof has passed every step.
- Whether a computer's snapshots include its signer keys.
- The notification extension's memory limit. Android's push payload limit
  was read as 4,096 bytes by one researcher and not found by another.
- Whether Apple's rule on chatbots and plug-ins not embedded in the binary
  (4.7) covers our agents.
- The chat app's real-time code between people, its vault code and its
  production hosting were not read. The A2A specification was read to
  about 40 per cent. RFC 9750 and the Matrix specification were read in
  part. Fetched pages were summarised by a small model before the
  researchers saw them; numbers must be re-read before anything is built
  on them.
- For MIMI: any implementation by Wire or Phoenix R&D, any
  interoperability report, the rule for two commits in one epoch at a hub.
  The Chrome root programme's dates for client-authentication
  certificates are relayed. The text of SPF, DKIM and DMARC, Meta's
  franking paper and WhatsApp's reference offer were not opened.
- Any product that ships human-only rooms with agents' work as embeds;
  any evidence that people want it; any public statement that people
  ignored an agent's text in the retired group chats.
- Any shared workstation in the chat app; any lease held by an agent
  from another machine in Choir.
- How an open federation behaves against a small operator.
- No lawyer has read any of this.

## Appendices

- [A1: encrypted and federated messaging](appendix-a1-encrypted-messaging.md)
- [A2: server-authoritative chat, open social protocols, agents in chat, agent protocols](appendix-a2-server-social-agents.md)
- [B: the product](appendix-b-product.md)
- [C: architecture options](appendix-c-architecture.md)
- [D: the relation to precommitment records](appendix-d-precommit-relation.md)
- [E: identity and addressing](appendix-e-identity.md)
- [G: the App Store path, the rename, organisation onboarding](appendix-g-app-store-onboarding.md)
- [H: federation with MLS; MIMI, Matrix and others; abuse and consent](appendix-h-federation.md)
- [I: build or adopt: the lead's synthesis and revised recommendation](appendix-i-build-or-adopt.md)
- [J: the case for adopting Matrix, and against](appendix-j-adopt-matrix.md)
- [K: XMPP, Wire, Air, Delta Chat and others; the cost of building](appendix-k-adopt-others-and-build-baseline.md)
- [L: the AT Protocol](appendix-l-adopt-atproto.md)
- [P: libsignal as the cryptographic core](appendix-p-libsignal.md)
- [Q: who ships post-quantum messaging, and how](appendix-q-who-ships-pq.md)
- [R: libsignal, a homeserver on Workers, the re-ranked options, and an experiment that ran](appendix-r-rerank-and-experiment.md)
- [S: the hybrid handshake on Matrix's crypto library, in its web build: an experiment that ran](appendix-s-hybrid-handshake-experiment.md)
- [T: the hybrid handshake against PQXDH and Olm: what is argued, what is assumed](appendix-t-handshake-analysis.md)
- [U: the handshake's groundwork: what was built to the specification, the vectors, the cross-test, and the ML-KEM options](appendix-u-handshake-groundwork-run.md)
- [The handshake's specification](../../design/hybrid-olm-handshake-spec-2026-12-09.md)
- [V: SimpleX compared: the room layer, its post-quantum ratchet, and what to take from it](appendix-v-simplex.md)
- F, the decisions for the owner, is the `decisions_for_the_owner` list of
  [the draft goal file](../../definitions/choir-chat-protocol-2026-12-09.md).

Where the synthesis differs from an appendix. Appendices A1 to G were
written before the owner's second direction: B, C, D and G assume an agent
is a member of a room and that a room lives at one home, and are
superseded on those two points by sections 3 to 5 here. No researcher
studied human-only rooms with embeds, or shared computers; their
design in the sketch is the lead's, from the owner's words, and has had no review. Where an appendix
says "summon" or "member agent", read it as the first version's model. B leaves encryption out of the
smallest version and G offers readable rooms first; the owner's words make
hybrid post-quantum encryption part of the feature. H recommends reports
go to the reporter's home first, where MIMI sends them to the hub only;
the synthesis follows H.
