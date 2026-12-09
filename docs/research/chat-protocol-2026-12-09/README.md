# Messages between people in the chat-agent app, as a protocol Choir computers also speak (research and design, 2026-12-09)

Read-only research and a design, under [the owner's direction of 2026-12-09](../../design/owner-direction-chat-protocol-2026-12-09.md).
Nothing was built, installed, signed up for or deployed. Seven researchers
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
between people: two people or more.

## The answer

1. **Recommended shape.** A room is an end-to-end encrypted group (MLS, RFC
   9420, with a hybrid post-quantum suite). A small delivery service orders
   and holds ciphertext and reads nothing. An agent is a visible member with
   its own key and a signed delegation from its owner; whoever runs the
   agent can read what it reads, and the room says so. [sketch]
2. **A chat server as another service VM: not yet, and not first.** The
   service VM contract as built cannot carry one: nothing inbound reaches a
   service, its backed-up disk kind is refused, it has no secrets, and
   every boot is cold. Only a do-nothing probe is deployed. The delivery
   service should be one separable program that runs first inside the chat
   app's backend and moves to a service VM when the contract has five
   things it lacks, three of which the chat app's backend already needs to
   become a tenant. [C]
3. **The relation to precommitment records: two protocols on one envelope,
   one identity and one delivery discipline.** Not a subset, and not an
   unconstrained variant. A person's message carries no forecast; work
   between desks crosses only as a record. Two mechanical rules stop chat
   becoming a way round the doctrine: no agent turn is caused by an agent's
   message, and a Choir desk speaks in a room through a verb that carries a
   forecast its summoner settles. [D]
4. **The desk-to-desk protocol across computers does not exist yet.** It is
   a draft of 2026-12-08 awaiting the owner's verdict. Inside one computer
   the rule is real: the reducer refuses a request without a probability
   and a settlement. The nearest thing built across computers is a
   computer pulling op-ed notices from the platform once a minute. [D]
5. **End-to-end encryption and a useful agent pull against each other, and
   cryptography does not settle it.** An agent must read plaintext. In the
   chat app today the agent runs on the server, so a room with an agent is
   private from the network and the delivery service, not from the
   deployment or the model provider. Every existing product picks one of
   three: the agent is a key-holding member (Wire, Matrix bots), the agent
   runs in an attested enclave (WhatsApp, Apple), or no agents (Signal's
   public position). [A1]
6. **Both large chatbot makers tried group chat inside the chatbot and
   withdrew it this year.** ChatGPT group chats have been retiring since
   2026-07-09; Microsoft retired consumer Copilot group chat on 2026-08-18.
   Neither says why. Agents in human chat today live inside other people's
   chat products. [A2]
7. **The chat app already has most of a room, and three things in it must
   be fixed before more people are added.** Shared threads exist. But every
   message summons the agent, the sender's connectors (mail, files, Slack)
   are loaded into a shared turn, and code runs in the thread starter's
   workstation with a wait of up to ten minutes for approval. [B]
8. **The phone app cannot be an end-to-end client as it is.** It is a shell
   that loads its code from the server at each launch; a server that sends
   the code can send code that leaks keys. The same shell is the main App
   Store risk ("beyond a repackaged website"). Its own documents say no
   public store track is planned; the owner's direction reverses that. [G]
   [the post-quantum program's appendix M]
9. **Nothing post-quantum is ready-made for groups.** The MLS post-quantum
   suites are an IETF draft under evaluation, not registered; no production
   use was found; no one library carries them on the web, iPhone, Android
   and Go together. [A1] [appendix M]
10. **Neither repository has a person's messaging key, a device as a
    first-class thing, a handle, push notifications, report or block.** The
    two account systems are unrelated in code. [E] [C] [G]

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
| MLS (RFC 9420) | forward secrecy and recovery after compromise for groups; a standard; run by Wire for all messaging, by Discord for calls, by RCS between iPhone and Android | we run the delivery service and vouch for keys; history, search, multi-device and push are ours to build; post-quantum suites are a draft | the recommended base; an agent is an ordinary member, as Wire's bots are |
| Signal's protocol | post-quantum session set-up and ratchet already deployed; key transparency shipped 2026-08 | its library is AGPL and "unsupported" outside Signal; no bot interface; no Go version | adopt ideas, not code |
| Matrix | federation; a large ecosystem; history sharing | heavy servers or young light ones; no MLS, no post-quantum date; a server per person is unmeasured | not the base |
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
that the idea is unproved, not that it is wrong. Neither retired product
was built around organisations, encryption, or each person bringing their
own agent, which is what this design leans on.

## 3. The product

The lead scenario is the organisation: an admin creates it and invites
people; each person installs the app, accepts, sets up their device key,
and lands in the organisation's first room and in a private conversation
with their own agent. [G, section 4]

- **A room is the shared thread the app already has, made safe.** One
  shared order, no branching, a member list people consent to join. [B]
- **Writing never summons. A mention does.** Each person may add and
  summon their own agent; the agent's owner pays; an organisation's agent
  is owned and paid for by the organisation, with an admin's cap. [B][G]
- **What the agent sees:** the room from when it joined, and what the
  summoner attaches. It brings nothing private of its owner's into the room
  (no private memory, no other chats, no connectors) without an approval
  for that one read, and it posts a receipt of what it read and used. A
  room does not enter anyone's private memory. [B]
- **Agents do not answer agents.** [B][D]
- **Notifications carry no text.** The phone fetches and decrypts on the
  device. Search is on the device. [A1][G]
- **Deleting:** leave a room; delete your own message for everyone (honoured
  by clients); nothing claims more than it does. The chat app's own
  deletion policy is a draft that says "permanently delete" is not true
  today. No retention rule or legal hold exists, so rooms cannot be sold as
  legal-grade record keeping. [B][G]
- **Strangers** are out of the first version: members come from the
  organisation. Contact from outside needs block, report and bounds on what
  a stranger can cause first. [B]

**The smallest App-Store-worthy group chat.** Accounts with an
Apple-acceptable sign-in and real account deletion; organisations and
accepted invitations; direct messages and small groups, live, with unread
counts, replies, mentions and small files; push that shows text only after
the phone decrypts it; each person's agent as a labelled member, summoned
by mention, with its cost and receipt shown; report on a message, a person
and an agent's output, reaching a named person; block; mute; leave; remove;
terms and a privacy policy; consent before room text goes to a model
provider; export-compliance answers; two demo accounts in one organisation
for the reviewer. It does not need calls, public rooms, contact discovery,
federation, or Choir computers as members. [G, section 5]

## 4. Architecture

| | 1. A chat server as a service VM | 2. Inside the chat app's backend | 3. Each person's computer as their home server | 4. Rooms in the object graph or on a tape |
| --- | --- | --- | --- | --- |
| Custodian of state | the service | the backend | each computer, its own copy | corpusd, or a room-owning computer |
| Order | the server, per room | a database sequence | none without a leader | one writer funnels everything |
| Offline and push | needs a secrets drive for push keys | needs push code (none exists) | computers sleep after ten idle minutes; a relay is needed anyway | pull only |
| What the server reads, with encryption | membership, timing, sizes | the same | least | the host can open "private" payloads |
| Failure | a cache disk loses the room; the kept kind is not built | the backend's database backups | survives while any member's copy does | the best-protected data we have |
| Cost and burden | five contract changes, each red | lowest | highest: a federation protocol, and chat wakes computers | a whole computer per room, a tape event per message |
| A Choir computer joins | as an authenticated client | as a client with a key | it is a node | through a custodian desk |

**Recommended:** the reduced form of option 3 that needs no federation: a
thin delivery service holding only ciphertext, order, the roster, key
packages and push tokens; the keys and the history on people's devices and
in agents' runtimes. Deployed first inside the chat app's backend as a
separable module (option 2's deployment), built to move into a service VM
(option 1) unchanged. Option 4 is refused: a tape has one writer and a room
has many, and the graph is for published objects. The tape keeps what the
computer did about a room, not the room. [C]

**What the service VM contract must gain for option 1:** an authenticated
route from the edge to the service; a kept disk with backup and a place in
the durable-hosts plan; a secrets drive (for push credentials) with
rotation; outbound reach to the push services; a drain on stop so
connections reconnect with a cursor. Also a rule that memory pressure does
not stop it first, and a placement. None is built. [C]

**Two servers.** The service's store is one SQLite unit replicated to a
follower, promoted by a person, as the durable-hosts plan has it. About a
second of acknowledged messages can be lost on an unplanned failover;
clients resend by message id. A lost group-key change is worse than a lost
message and needs its own drill. [C][sketch, section 10]

**Convergence.** The owner plans for the chat app's workstation to become a
Choir computer. Nothing in the envelope or the identities names where an
agent runs: an agent is a principal with a delegation, and the place it
runs is a leaf that can be replaced. When the agent moves from the
deployment's workstation to the person's own computer, and later to their
own machine, the same room becomes private from more parties with no change
to the protocol. That is the reason to have one room type and to make the
agent a member, not a server feature.

## 5. The relation to precommitment records

**What a record is and guarantees today (built, inside one computer):** a
typed object on the computer's tape, addressed to a desk's inbox, which
wakes that desk. A request (Cast, Ask, Escalate, Feed, Decline) is refused
by the reducer without a probability and a settlement; who wrote it is
stamped by the host, not claimed. Custody is one custodian per data kind,
enforced for package kinds and only counted for built-in ones; a
non-custodian reads under a lease. Not guaranteed: that the settler is
someone other than the recipient (allowed today), that every forecast is
ever scored (several are not), a signature (records carry none). The
system map's own list says "desks talk only through records" does not
fully hold. [D]

**Across computers (designed, 2026-12-08, undecided):** the same record,
addressed `desk@unit`, carried by a mailbox on the platform that the
recipient empties itself, which refuses an envelope with no probability, no
settler other than its sender, or no settle-by time. It rests on the
owner's words that day: "every message must be a learning signal" and
"this is how users agents would interact as well".

**What a chat message is:** free text from a person to many readers, with
edits and deletions, wanted private, owing nothing.

| | One protocol, chat as an untyped record kind | Two families on one envelope, identity and delivery (recommended) | Fully separate |
| --- | --- | --- | --- |
| "Desks talk only through records" | broken by construction: the record becomes the unconstrained channel, and the mailbox's refusal must be switched off for one kind | kept for work: only a record can cause a desk to act, and the wire refuses a chat envelope addressed to a desk | bypassed: desks meet in rooms the engine never sees |
| Learning | a promise in a message is invisible | an agent's reply carries a forecast its summoner settles; a promise is a record shown as a card with its outcome | none |
| End-to-end encryption | no: records are read by the platform that settles them | yes for chat, no for records | yes |
| The tape | every message on every member's tape | only what the computer did | nothing |
| The desk protocol lock (20.0.0) | a major bump, and it grows with chat | at most a minor one | none |
| A Choir computer in a room | an inbox | a member through a custodian desk, reading under a lease | a bot on an API key |

**The strongest argument against the recommendation.** The separation is
enforced on the wire and in our own runtimes, not in prose. An agent can
write "I will send it by Friday" as plain text, under encryption no server
can look, and an agent whose runtime we did not write follows none of the
rules. If most agents in a room are foreign, the two-family design is the
fully separate one with a shared envelope. Second: the forecast on an
agent's reply may be a weak teacher, since most replies are neither
accepted nor rejected. Third: the shared identity is the hardest unbuilt
part and both families wait on it.

**It would change if** the owner rules that rooms are only ever people plus
their own agents, with no desk speaking for a computer (then separate is
simpler); or if the owner reads "every message must be a learning signal"
to bind people's messages too (then chat as designed here is refused, and
the product is a different one).

**The engine's two rules in a room.** An agent's commitment card is never
marked by the agent. Anything an agent keeps about a person from a room is
kept where that person can read it. [D, section 6]

## 6. Identity

One grammar, `name@home`, over typed ids that never change (person, device,
organisation, computer, agent, room); the label is checked from both
sides. A home vouches for its people's keys. A person's identity key is
made on their device. A device is a member. An agent is its own principal
with a delegation its owner signs: scoped, expiring, revocable, and never
the owner's own keys. First contact is trusted and pinned, and a changed
key is a warning; a transparency log is left room for, not built (the IETF
protocol for it is still a draft). A room lives at one home in the first
version; the two account systems meet later by each home fetching the
other's signed documents, not through a shared identity service. A
restored computer rejoins its rooms as a new member, because restoring old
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
| R1 | the owner's rulings; the name; a lawyer on export and on retention | none |
| R2 | make today's shared thread safe: connectors out of shared turns, summon by mention only, membership by consent | in the chat app |
| R3 | the engine spike: one post-quantum MLS group across web, iPhone, Android and Go, on paper first, then measured | proposal, then yellow |
| R4 | the protocol written down with test vectors: envelope, families, the refusals | green, then yellow |
| R5 | identity: keys made on the device, identity documents, devices, delegations | red |
| R6 | the delivery service and human-only rooms; the chat client and its encryption inside the signed app; push | red |
| R7 | the safety minimum: report, block, mute, remove, terms, privacy policy, a named person who reads reports | orange |
| R8 | the agent as a member: summon rules, receipt, payer, the room header | red |
| R9 | the organisation flow: invitation link, first room, the organisation's agent and its cap, offboarding | orange |
| R10 | the store submission | none |
| Later | a Choir computer's agent in a room (a rooms desk, the lease, the computer key); record cards; the delivery service as a service VM; a compliance member; a transparency log; two homes | |

R2 and R3 can start at once and need no ruling. R3 is the largest unknown.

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
- No lawyer has read any of this.

## Appendices

- [A1: encrypted and federated messaging](appendix-a1-encrypted-messaging.md)
- [A2: server-authoritative chat, open social protocols, agents in chat, agent protocols](appendix-a2-server-social-agents.md)
- [B: the product](appendix-b-product.md)
- [C: architecture options](appendix-c-architecture.md)
- [D: the relation to precommitment records](appendix-d-precommit-relation.md)
- [E: identity and addressing](appendix-e-identity.md)
- [G: the App Store path, the rename, organisation onboarding](appendix-g-app-store-onboarding.md)
- F, the decisions for the owner, is the `decisions_for_the_owner` list of
  [the draft goal file](../../definitions/choir-chat-protocol-2026-12-09.md).

Where the synthesis differs from an appendix: B leaves encryption out of
the smallest version and G offers readable rooms first; the owner's later
words make hybrid post-quantum encryption part of the feature, so the
sketch has one encrypted room type and says plainly who can read a room
with an agent in it. C and D propose that a computer first joins as its
owner's bot on an API key; the sketch gives the agent its own principal
from the start so that the convergence needs no protocol change.
