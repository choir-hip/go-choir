# I. Build or adopt: Matrix, the AT Protocol, XMPP and others against our own hub (the lead, 2026-12-09)

The owner asked, after the revised report: "should we just use a messaging
system already built like matrix?" and then "or atproto?". The first
report set Matrix aside ("not the base") when agents were members of
rooms. Since then the owner has made the chat layer a plain, human-only,
federated messaging protocol with AI content as links, which is what
existing systems already are. So the question is open again. This page
is the lead's synthesis of three researchers' pages, each written to
argue its side as hard as the evidence allows:
[J, Matrix](appendix-j-adopt-matrix.md);
[K, XMPP, Wire, Air, Delta Chat and others, and the cost of building](appendix-k-adopt-others-and-build-baseline.md);
[L, the AT Protocol](appendix-l-adopt-atproto.md). Facts are theirs,
from primary sources read 2026-12-09, with their marks; the judgment is
mine. Nothing was installed or run for this page.

**Read with [appendix R](appendix-r-rerank-and-experiment.md)**, written
after the owner answered this page: it adds libsignal, re-ranks the
options, replaces the time table below with agent-hours, and reports an
experiment that did run.

## The answer

1. **The recommendation changes.** Adopt Matrix for the room layer:
   homeserver, federation, accounts, media, report and block, and the
   client library. Do not write a hub or a home-to-home protocol now.
   Keep as ours what was always ours: the app, embeds and the artifact
   store, private agents, shared computers.
2. **It is conditional on one thing: post-quantum.** Stock Matrix is
   classical and has no date. The condition is that hybrid key agreement
   can be carried inside Matrix by us (the unmerged PQXDH change to
   Matrix's own crypto library) and that the post-quantum program
   accepts that as meeting the requirement. If not, adopting Matrix
   means writing our own MLS inside it, which costs what building costs
   plus Matrix; then build.
3. **If we build, do not start from nothing.** Air, by the team that
   maintains OpenMLS and co-writes the MIMI drafts, is an open MLS
   messenger with a home server shaped like our sketch. It is AGPL, as
   the chat app is.
4. **The AT Protocol is not a messaging system.** It has no encryption,
   no message routing and no push; Bluesky's own chat is one central
   service. Its identity layer is good and public and classical. Use
   none of it in the first version; allow an AT Protocol handle as a
   verified alias later.
5. **XMPP, Wire, Delta Chat and the rest each miss at least two
   requirements.**
6. **The reasoning rests on reading, not measurement.** A two-week
   experiment, described at the end and not run, would decide it.

## Why the first verdict no longer holds

The first report's reasons against Matrix were: an agent must be a
key-holding member and Matrix bots are that anyway, so nothing gained;
no MLS; no post-quantum date; heavy servers. The owner's model removed
the first: there is no agent in a room, an embed is a link, and a
private agent posts through its person's client. J: "Embeds, private
agents and no agent in the room need no Matrix feature." What we were
about to design (hub per room, signed calls between homes, consent, a
report route, a conformance suite so that "anyone can host") is a
federated messaging protocol, and nobody else would speak it. Matrix is
one that thousands already host.

## The candidates against the eight criteria

| | Matrix | Our own hub on MLS libraries | AT Protocol | XMPP |
| --- | --- | --- | --- | --- |
| 1. Encryption; post-quantum | Olm and Megolm, mature, classical. A tracker of every elliptic-curve use was opened 2026-12-04; the key-agreement change (PQXDH) has had code open since 2024 and was "on hold ... waiting on funding" and an audit on 2026-06-04; no date. MLS: "Not Yet". We can add our own layer two ways (below) | MLS; hybrid suites in OpenMLS behind a flag whose code points changed between releases; the audit does not say it covered them; no Go engine | none in the protocol; identity keys all classical; a direction for post-quantum published 2026-12-04, no dates | OMEMO: classical, still Experimental; no MLS or post-quantum work found |
| 2. Federation | deployed for years; costs known and paid: the 2025 state-reset flaws fixed by room version 12, abuse floods in public rooms, 13 Synapse advisories in 2026. Can be closed to a list or turned off by named options | ours from zero; MIMI unfinished; the one open MIMI implementation is a four-commit fixture | real and large, for public data; it does not carry messages | deployed twenty years; weak server authentication history and a standing spam problem |
| 3. Free toward the App Store | report, ignore, lock and suspend, invite blocking, authenticated media, deactivate; a client library its authors call production ready, with Swift, Kotlin and web bindings; a push gateway specification. Not free: the app, our own push gateway and Apple key, a person who reads reports | nothing; K lists 18 things to write | sign-in libraries; nothing for private messaging | servers; a stale Swift library; iPhone push needs a special Apple entitlement |
| 4. Our three additions | an embed is a message with a link and a field; a new version is a message edit; a private agent acts through its person's client; shared computers: nothing, either way | the same | records are public and keep no guaranteed history, so the private, versioned artifact does not fit; an organisation can be an identity | the same as Matrix |
| 5. Running it | Tuwunel or continuwuity: one Rust binary with an embedded store, Apache-2.0, no memory figure published. Synapse: Python, PostgreSQL, a separate sign-in service that supports only Synapse, and a push gateway. Not measured | one program we write; Air shows Rust, PostgreSQL and an object store | a personal data server runs in 1 GB; the messaging service is still to be run | Snikket: 10 to 15 people in 128 MB |
| 6. Interop on day one | every Matrix user and home, if we use stock encryption and open federation; none for content if we carry our own encryption. An asset only if the owner wants strangers to reach our people; the evidence is that open federation is where the abuse comes from | nobody | handles of an existing network; messaging only through one partner app | every XMPP user |
| 7. Licence and governance | client library and the light servers Apache-2.0; Synapse, its sign-in service, the push gateway and the Element apps AGPL-3.0 or paid (Synapse was Apache-2.0 until 2023-11). The Foundation is thinly funded and leans on one company, whose head leads the project | MIT and Apache libraries; our own governance | MIT and Apache; one company runs the relay, the app view, the chat service and, until shown otherwise, the identity directory | permissive servers; a volunteer standards body |
| 8. Time to a first store version (guesses, below) | shortest | longest | adds to either | at least as long as building |

Wire: MLS in production, but its documents call federation "work in
progress", no post-quantum was found, and the library we would link is
GPL-3.0. Delta Chat: no forward secrecy today and any member can remove
any other. SimpleX says it is not federated. Germ is one-to-one only.
Nextcloud Talk, Mattermost and Zulip are not end-to-end encrypted. [K]

## Matrix and post-quantum: the three ways, plainly

| | What it is | Gives | Costs |
| --- | --- | --- | --- |
| M0 | stock Matrix, classical | everything in row 3; day-one interop; the shortest path | the owner's stated feature, hybrid post-quantum encryption, is not met until Matrix ships it, undated |
| M1 | stock Matrix, with the PQXDH key-agreement change carried in our clients' copy of Matrix's crypto library | room keys are exchanged under a hybrid agreement, which is the protection against recording now and decrypting later; rooms, servers and moderation stay stock; classical fallback to stock clients can be allowed or refused | we carry an unmerged, unaudited change to a crypto library until upstream lands it; signatures stay classical (as they do in most MLS hybrid suites); server-side key backup is classical and would be off or replaced; only our clients get the protection. Whether this meets the requirement is the post-quantum program's ruling, not mine |
| M2 | our own hybrid MLS ciphertext in custom Matrix events | the cryptography the post-quantum program picked | stock clients read nothing, so interop is gone; Matrix gives MLS no single order of commits, so we add the hub convention anyway; key backup, verification and recovery are rebuilt; the client is wholly ours. J's case against: "the same cryptographic work as building our own protocol, plus the cost of Matrix" |

M1 was not studied by a researcher as such; it follows from J's facts
(the change exists as open code and its maintainers want funding and an
audit) and is the least-examined step in this page.

## The case for adopting, and the case against, at their strongest

**For.** The product's reason to exist is not messaging. The owner asked
for plain, human-only messaging with federation and moderation, which is
what Matrix is. What Matrix learned the hard way is now code and
specification: authenticated media, report endpoints, ignore lists the
server enforces, lock and suspend, invite blocking, policy servers, a
repaired state resolution. Two kinds of server exist under two licences.
The client library is what Element X runs on. "Anyone can host a server
and the servers can interoperate" is true of Matrix today and would be
true of our protocol only after a specification, a conformance suite and
someone else caring. Stations R3, R4, most of R5, and R8 of the report's
order of work fall away or shrink. [J, sections 5 and Q10]

**Against.** The one thing we most need from the encryption layer is the
one thing Matrix lacks and cannot date. Its MLS work is research with
competing drafts, and the Foundation's own board names fragmentation as
a risk. The server is not free to run: a security cadence (11 advisories
on one day in July 2026), most of them about what a remote server can do
to ours; a Foundation with a small budget; a main server whose licence
changed once already. Every server in a room holds that room's
membership and timing. And our design already avoided what hurt Matrix
(consent before contact, one orderer, no directory), so "learned the
hard way" lands mostly where we were not exposed; report and block are
small to write; push and the client are ours either way. [J, section 6]

**Weighing them.** The against-case is strongest if we must write our
own MLS (M2); then it is right, and we should build. It is weaker than
it looks otherwise: the things it calls small (report, block, the
home-to-home protocol, identity, a conformance suite, a second
implementation) are five of the report's red and orange stations, and
"anyone can host" has no meaning while we are the only implementers.
Building also carries an unaudited post-quantum suite; the two paths are
level on that. What building keeps is MLS's stronger group properties,
less metadata at other servers, and control. What adopting keeps is
time, a real federation, and other people finding the bugs first.

## The AT Protocol

- **Not a messaging layer.** No end-to-end encryption, no MLS, no
  routing of messages, no push, no mailbox. Bluesky's direct messages
  and group chats (2026-06-11) are one central service its moderators
  can read into. No first-party plan for encrypted messaging was found.
  The non-public layer, spaces, entered public beta on 2026-12-01 and
  says of itself "access control, not confidentiality". [L]
- **Identity is the valuable part**: an id that survives a change of
  host, handles that are domains checked both ways, a sign-in profile,
  MIT and Apache code with a Go client, a personal data server that runs
  in 1 GB. Could `name@home` simply be an AT Protocol identity? It could
  be bound to one; Germ does this, publishing a key package record and an
  anchor key, and carries its hybrid post-quantum MLS messages on its
  own mailboxes. But the identity is public, every key in it is
  classical with no date for a change, each identity change depends on
  one directory whose hand-over to an independent body was not
  confirmed, and there is no official Swift or Kotlin library.
- **Embeds as records in a person's repository**: addressable, yes.
  Versioned in the sense we need, no: old versions of a record are not
  guaranteed retrievable, and records are public. The sketch's private
  artifact with its key in the link does not fit.
- **The mixed design** (AT Protocol for identity and artifacts, Matrix
  or our hub for rooms) removes only the identity-document work and adds
  a second account system, a public identity graph and a dependency. L's
  smallest version is the right size: keep our identity, and let a
  person attach an AT Protocol handle as a verified alias. Not in the
  first version.

## Time, estimated plainly

These are guesses. Neither repository has a measured pace for work of
this kind, and audits, legal reading and App Review do not speed up.

| Path | To a first store version | Why |
| --- | --- | --- |
| Matrix, classical (M0) | 3 to 5 months | a client on the library, sign-in mapping, push, the safety screens, the store work |
| Matrix with hybrid key agreement carried by us (M1) | 5 to 8 months, plus an audit | the above, and finishing and carrying a change to a crypto library |
| Matrix with our own MLS inside (M2) | 10 to 16 months | the cryptographic work of building, and Matrix to run |
| Our own hub on MLS libraries | 12 to 18 months | every station R3 to R11; five of them red |
| Either, with AT Protocol identity | add 1 to 3 months | a second system and a binding nobody but Germ has shipped |

## What would flip the recommendation back to building

1. The post-quantum program rules that hybrid key agreement in Olm does
   not meet the requirement, or the change cannot be finished and
   audited. Then Matrix means M2, and M2 loses to building.
2. The light homeserver does not fit our two servers or a service VM, or
   its security cadence is more than we can carry.
3. The client library cannot be shipped inside the signed app on the
   web, iPhone and Android under the rule that shared code is Exact and
   native code needs a reason. (Protecting stored keys is a reason the
   operating contract already accepts.)
4. The owner wants MLS's group properties and minimal metadata at other
   servers from the first version, over time to market.
5. Air's federation and post-quantum code are shown to be switched on
   and it gains a web client; then building starts much further along.
6. Matrix's stewardship fails: the Foundation, or the licence of what we
   depend on.

And what would flip it toward stock Matrix with no change (M0): the
owner ruling that the first store version may ship classical encryption,
said plainly, with post-quantum to follow.

## The smallest experiment that would decide (described, not run)

It needs installs and builds, which this program may not do; it is a
station for the owner to authorise. One builder, about two weeks.

1. **Two homes.** Two light homeservers (Tuwunel) in two scratch VMs the
   size of a service VM, federating with each other only. Twenty
   scripted users, five rooms, ten thousand messages. Record memory and
   disk idle and loaded; stop one home and watch the rooms.
2. **The client inside the signed app.** In the chat app's shell, the
   web client library with its crypto bundled in the app, not loaded
   from the server; and a few hundred lines of Swift on the library's
   Swift binding. Sign in through the chat app's own accounts; make an
   encrypted room across the two homes; send a message with a link and a
   card field; edit it.
3. **Push.** The push gateway with content-free notifications; the
   iPhone extension fetches and decrypts.
4. **Post-quantum.** Build the crypto library with the PQXDH change;
   establish a session between two test clients and pass a room key
   over it; list what else in the library must change. Beside it, put
   one hybrid MLS ciphertext from OpenMLS into a custom event, to price
   M2.
5. **Safety.** Report, ignore, suspend, the federation list.

It decides on: memory under the service VM's size or not; the library
bundled on three platforms or not; a room key carried under hybrid
agreement or not; days spent.

## Not found, and not done

- Memory and disk for any small homeserver. [J]
- Whether the Matrix client library has a place to plug in a second
  encryption layer; how it draws unknown event types. [J]
- Any open MIMI home server; any production post-quantum MLS; whether
  Air's federation or post-quantum code is switched on. [K]
- Whether GPL or AGPL code can ship through the App Store: a lawyer's
  question. [K]
- Any first-party AT Protocol plan for encrypted messaging; proof that
  the identity directory has changed hands. [L]
- M1 has had no researcher and no reviewer. The post-quantum program has
  not been asked. Several of the researchers' facts come from summaries
  of pages by a small model and are marked so in their appendices.
- The lead re-read two facts directly. Air's repository exists, is
  AGPL-3.0, and says of itself "It's still early days". The PQXDH
  change to Matrix's crypto library is an open draft, opened 2024-01-30,
  whose author wrote on 2026-06-04 "No updates, still on hold"; it uses
  Kyber, the algorithm's name before it was standardised as ML-KEM, so
  finishing it includes moving it to the standard.
