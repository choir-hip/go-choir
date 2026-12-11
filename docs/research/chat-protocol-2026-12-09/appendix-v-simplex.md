# V. SimpleX compared: the room layer, its post-quantum ratchet, and what to take from it (the lead, 2026-12-09)

The owner: "also, more chat research: instead of matrix, how does
simplex compare: https://github.com/simplex-chat/simplex-chat". This
page answers from SimpleX's own sources, read on 2026-12-09 by two
researchers (the two repositories, the protocol documents, the three
Trail of Bits reports, the blog) and put against the same eight
criteria as Matrix in [appendix I](appendix-i-build-or-adopt.md).
Nothing was run: the smallest experiment needs relays that are
published for Linux only (below). Some of what follows is the
company's description of itself; where only it says so, that is
marked.

## The answer

**Stay with Matrix homeservers and our own handshake. Do not make
SimpleX the room layer. Take two things from it: a design idea and a
warning.**

SimpleX is the strongest system looked at for hiding who talks to
whom, and it has shipped a hybrid post-quantum ratchet for
person-to-person chats since April 2024, which Matrix has not. But on
the points this program is held to it does not fit:

- **Its groups are not post-quantum.** Its own announcement says
  groups "do not support quantum resistant encryption yet", and the
  code on its main branch today joins group links with the
  post-quantum part off. The owner's headline feature would hold for
  direct messages only.
- **Its servers do not interoperate; its clients do.** "The server
  nodes ... do not communicate with each other". Anyone can host a
  relay and any client can use any relay, but there is no room or
  account that lives on a home and is reached from another.
- **There is no web client and no way to make one short of writing
  the protocols again.** The core is a Haskell library; no browser or
  WebAssembly build exists, and a request for one has been open since
  2022.
- **One profile lives on one device.** Their words: "a complex and
  unsolved problem". Our design has a person on a phone and a browser,
  and a private agent acting for them.
- **There are no names.** No `name@home`, no accounts, no
  organisation, no way for an admin to see who is a member. That is
  the design's purpose, and it is the opposite of an organisation's
  onboarding.

## 1. What it is

A conversation is a pair of one-way queues, each on a relay chosen by
its receiver. There are no user identifiers at all: "there is no
re-used identifier or credential between queues". People connect by a
one-time link, a QR code or a reusable address. A relay holds
ciphertext until it is delivered, sees that a queue is used and the
receiver's network address (unless Tor is used), and cannot read or
link conversations. Since version 6.0 a sender reaches the receiver's
relay through a second relay, so neither sees both ends. Files go by a
second protocol (XFTP) through file relays.

**Federation, in the owner's sense, is half met.** "Anyone can host a
server": yes, by design, and a client can be pointed at our relays;
the company says over 1,000 community relays exist (its own count).
"The servers can interoperate": they do not talk to each other, except
that a sender's relay forwards a message to the receiver's. What
interoperates is every client with every relay. For people talking to
people that reaches the same end. It does not give a room that lives
somewhere, a home that vouches for a name, or a place for a Choir
computer to answer at.

## 2. Encryption, and its post-quantum state today

| | SimpleX today |
| --- | --- |
| Person to person | a double ratchet with encrypted headers; the first keys agreed on Curve448; AES-256-GCM; HKDF with SHA-512 |
| Post-quantum part | Streamlined NTRU Prime (sntrup761) as a KEM run beside the Diffie-Hellman in **every ratchet step**, so recovery after a compromise is post-quantum too, which PQXDH and our handshake do not give |
| Since | opt-in in version 5.6 (March 2024); on by default for direct chats in 5.7 (April 2024) |
| The KEM | not ML-KEM, by choice: their document says it was "chosen over ML-KEM"; no plan to change was found |
| Groups | not covered (above). Their plan was small groups of "10-20 members"; key generation is slow on phones |
| Authentication | classical, and there are no identity keys: trust rests on the link and an optional security code |
| Cost | "~2-4kb" added to each message |

**The audits, plainly.** Three by Trail of Bits. 2022: the messaging
library, before any post-quantum work. June 2024: a one-week design
review of the protocols, whose report does not discuss the
post-quantum ratchet. June 2026 (final November 2026): two
engineer-weeks, by the auditors' statement "almost exclusively" an
AI-aided review, with the post-quantum ratchet in scope; 75 findings,
six high. Two medium findings on the post-quantum handshake are
recorded as "Unresolved. The team accepts the issue": the KEM's public
key and ciphertext are not bound into the handshake, and invitation
parameters are not authenticated. No formal model of the ratchet was
found.

So, to the question as asked: **SimpleX has a hybrid post-quantum
ratchet in production and Matrix has none; it has been looked at by an
outside firm and ours has not; and it is not audited to a standard
that settles anything.** It covers direct chats only, uses a KEM other
than the one the post-quantum program asked for, and carries two open
findings of exactly the kind our specification closes (ours binds the
KEM key and ciphertext into the derivation, and authenticates the
prekey by signature).

## 3. Groups, devices, history, search

- **Groups** are every member connected to every other, each message
  sent separately to each member: "designed for small groups ... not
  more than 100 or so members" (the company). The member list lives on
  members' devices and can diverge. The 2026 audit found that a relay,
  or an admin, can forge group events, partly fixed.
- **Large groups** became a different thing, channels (2026), carried
  by chat relays that can read the content.
- **Several devices:** not supported; a desktop can drive a phone's
  profile over the local network.
- **History for a new member:** up to 100 recent items, sent by a
  member. **Search:** on the device only.
- **Reports** go to a group's moderators, never to an operator.

## 4. How our model fits

| Ours | In SimpleX |
| --- | --- |
| Human-only rooms | fits; small groups only, not post-quantum |
| An embed as a link in a person's message | fits: a message with a link; whether a later version can replace it was not checked |
| A private agent placing an embed on its person's behalf | does not fit: the agent would need to be the person's second device, and there is none. It could drive the person's only profile through the bot interface, which then cannot be on the phone, or join as a separate member, which our design rules out |
| Shared computers | nothing, either way |
| `name@home`, and a home that vouches | absent by design; public names exist for businesses and channels only, on an Ethereum registry |
| An organisation onboarding its people, an admin seeing membership | absent; the nearest thing is a business address answered by a bot |
| Our agents' delegations | would need identity keys the protocol does not have |

Its model does not merely lack these; it is built to make them
impossible for a server to know. An organisation's onboarding wants
the reverse.

## 5. Libraries, licence, relays

- **Embedding.** A Haskell core behind a C interface, which the
  official iPhone and Android apps link as a prebuilt library. No
  package for other apps was found; we would cross-compile Haskell.
  Nothing for a browser. The supported outside interface is for bots:
  the command-line client as a local WebSocket server, and Node and
  Python libraries that run the core in-process.
- **Licence.** Stock AGPL-3.0 for the core, relays, apps and
  libraries, with no store exception and no commercial licence found;
  their conditions require clients built on the code to publish
  changes under it. Our repositories are public, so source is not the
  obstacle; a store's terms against AGPL are a lawyer's question, as
  with libsignal. The name and logo may not be used in any software's
  branding. The protocols are pledged to the public domain.
- **Our own relays.** Prebuilt for Ubuntu only (message, file and
  notification relays), with Docker images; memory figures are not
  published. A password limits who may create queues on a relay, not
  who may send to them, so our people could still talk to anyone.
- **Governance.** A company, funded by investment (2024), donations
  and a crowdfunding round (2026), with a foundation announced in 2026
  and not shown as complete.

## 6. Toward the App Store

- **Push.** On iPhone a notification relay sends end-to-end encrypted
  notices; the relay's default configuration carries SimpleX's own
  Apple identifiers, so an app of ours needs its own rebuilt relay. On
  Android there is no push: the app keeps a background service.
- **Report and block.** Reports reach a group's moderators only; by
  design no operator can act on a private conversation. Whether App
  Review accepts that for an app of ours was not found.
- **Account deletion** is deleting local data; there is no account.

## 7. The eight criteria

| | SimpleX as the room layer | Against Matrix with our handshake |
| --- | --- | --- |
| 1. Encryption; post-quantum | hybrid ratchet shipped for direct chats, reviewed, two open findings; groups classical; a KEM we did not choose | worse on groups, the case that matters; better on direct chats today and on ratchet recovery |
| 2. Federation | anyone hosts a relay; relays do not talk; no rooms or names at a home | does not meet "the servers can interoperate" as Matrix does |
| 3. Free toward the App Store | apps exist, but none of it is ours to reuse as a library; push tied to their Apple identity; no operator-side moderation | worse |
| 4. Our three additions | embeds fit; the private agent and organisations do not | worse |
| 5. Running it | small relays, simple; Linux only | similar or lighter |
| 6. Interop on day one | every SimpleX user, if we ship their core unchanged | similar in kind, smaller in number |
| 7. Licence and governance | AGPL throughout, one company | worse: Matrix's client library is Apache-2.0 |
| 8. Time | below | longer, because of the web |

Agent-hours, guesses, to a first store version's chat:

| Work | Agent-hours |
| --- | --- |
| The core cross-compiled and linked into our iPhone and Android builds, driven from the shared code | 40 to 80 |
| Our own notification relay, rebuilt for our Apple identity | 10 to 20 |
| A web client: the queue, agent, ratchet and chat protocols written again for a browser | 300 to 500, and unaudited |
| Names, organisations and the agent as a second device, on a protocol built to prevent them | not estimated: it is a redesign of theirs |
| Their ratchet's idea (a KEM in every ratchet step) added to our Olm sessions with ML-KEM-768 | 30 to 60, and a change to the crypto library itself, which our handshake avoided |

## 8. What to take

1. **The warning.** An outside review of a shipped post-quantum
   handshake found the KEM's key and ciphertext unbound and the
   offered keys unauthenticated. Our specification binds and signs
   both. That is the best outside evidence so far that the reviewer's
   items 2 and 3 were the right ones to do first.
2. **The idea, for later.** A KEM in the ratchet's steps gives
   post-quantum recovery after a compromise; ours protects only the
   first keys. It is the natural second stage, it is what Signal's
   newer ratchet also does, and it is not cheap groundwork.
3. **Not the code**: AGPL, Haskell, no browser, a different KEM.

## 9. The ranking, revised

Unchanged at the top.

| Rank | Option | Change |
| --- | --- | --- |
| 1 | Matrix homeservers, room keys under our hybrid handshake | stands |
| 2 | Matrix homeservers, libsignal sessions for room keys | stands |
| 3 | MLS with a hybrid suite on our own hub | stands; the named exit |
| 4 | SimpleX pieces inside our design | new: the ratchet idea only, later |
| 5 | SimpleX as the room layer | new: fails on groups, the web, devices and names |
| 6 | libsignal on our own federated hub | was 4 |
| 7 | A Matrix homeserver on Workers | was 5 |

**What would flip it to SimpleX as the room layer:** the owner
deciding that hiding who talks to whom is the product, ahead of
organisations and names; and dropping the web client from the first
version; and a lawyer clearing AGPL in the stores; and either
accepting post-quantum for direct chats only, or SimpleX shipping it
for groups. All four, not one.

## 10. The smallest experiment (described, not run)

Two relays of our own and two command-line clients exchanging a
message and a link. A prebuilt client exists for this Mac; the relays
are published for Ubuntu only, Docker is not running here, and a
Haskell build is far over an hour on a machine that is short of
processor. It needs a Linux machine, which the limits do not allow.
It would show that their clients work on our relays, which their
documents already say; it would not touch any of the five reasons
above.

## Not found, and not done

- Any statement that groups are post-quantum today; a plan for
  ML-KEM; a formal model of the ratchet.
- Whether the 2024 review examined the post-quantum ratchet. The 2026
  report was read in its summary, scope, post-quantum and group
  findings and fix table, not every finding.
- A package of the core for other apps; a browser build; memory
  figures for relays; a hard limit on group size.
- App Review's position on an app with no operator-side moderation;
  the store's position on AGPL.
- Outside criticism was not searched; nearly everything here is from
  SimpleX's own documents and its auditors.
- Nothing was run.
