# MLS: Messaging Layer Security, and its post-quantum drafts

Read 2026-12-09 from primary sources, for [the room protocol sketch](../design/room-protocol-sketch-2026-12-09.md).
**Nothing in this repository uses MLS.** This page exists because the sketch
recommends it and because its post-quantum part is newer than any model's
training data: do not answer about suite numbers, library versions or draft
status from memory. Marks: **verified** (read on the primary page that day
through a fetch tool that summarises pages; re-read the page before coding a
number), **relayed**, **not found**. The fuller tables and every URL are in
[appendix A1](../research/chat-protocol-2026-12-09/appendix-a1-encrypted-messaging.md)
and in the post-quantum program's messaging appendix (lane `pq-research`,
`docs/research/postquantum-2026-12-09/appendix-m-messaging.md`), which is the
authority on algorithms and libraries.

## What it is

- **RFC 9420** (July 2023, Proposed Standard): a group key agreement and
  message protection protocol. A group has epochs; a commit moves the group
  to a new epoch with new keys. **RFC 9750** (April 2025, Informational) is
  the architecture. **Verified.**
- It gives forward secrecy and post-compromise security to a group, with
  cost that grows with the logarithm of the group size. **Verified** (RFC
  9750).
- Each device is a member (a leaf). A person with three devices is three
  leaves. **Verified.**

## The two services it assumes, and what each can do

| Service | Does | Can | Cannot |
| --- | --- | --- | --- |
| Delivery service | stores key packages, routes messages, picks one commit per epoch | see membership (depending on deployment), timing and sizes; drop, delay or partition | add itself to a group or learn the group key |
| Authentication service | binds an identity to a signature key | impersonate a member if compromised | read messages by itself |

RFC 9750: "MLS assumes a trusted AS but a largely untrusted DS". **Verified.**

## What it does not do

- **Ordering.** The group must agree on one commit per epoch; something has
  to pick. In every deployment found that is a server.
- **History.** A new member "will not gain access to the history". Sharing
  earlier messages is the application's job.
- **Access control.** MLS "does not itself enforce any access control on
  group operations": who may add or remove is ours to define.
- **Metadata.** It hides content, not who is in a group or when they write.
- **Federation.** `draft-ietf-mls-federation-03` expired in 2023.

All **verified** in RFC 9750 (the first 100,000 of its 124,000 characters
were read).

## Who runs it (2026-12-09)

| Who | What | Mark |
| --- | --- | --- |
| Wire | all messaging; general availability April 2025; bots ("Apps") as group members since May 2026 | verified, Wire's blog |
| Discord (DAVE) | voice and video only; required since 2026-03-01; text is not end-to-end encrypted | verified, Discord's blog and protocol document |
| RCS between iPhone and Android | Universal Profile 3.0 is "based on" MLS; rollout began 2026-05-11 | verified, GSMA |
| Webex | meetings only | verified, a 2023 post |
| Matrix | not shipped ("Not Yet", page dated 2025-06-20) | verified |

## Post-quantum status

- **`draft-ietf-mls-pq-ciphersuites-08`** (dated 2026-11-18): hybrid and
  pure ML-KEM suites. On 2026-12-09 it was in IESG evaluation, on the
  telechat agenda for 2026-12-17, with a DISCUSS position open and the IANA
  review marked "Not OK". **It is not an RFC.** **Verified** (datatracker).
- **No post-quantum suite is registered.** The IANA MLS registry held only
  the RFC 9420 suites on 2026-12-09. **Verified** (the post-quantum
  program's read).
- **Most hybrid suites keep classical signatures.** The draft's suites that
  combine ML-KEM-768 with X25519 or P-256 sign with Ed25519 or ECDSA; three
  suites sign with ML-DSA; none signs with both. Two readings of the draft's
  suite table that day disagreed in detail, and the draft's own table has an
  open error, so the code points may move. **Verified, with that caveat.**
- **`draft-ietf-mls-combiner-02`** (a classical group seeded from a
  post-quantum one, to spread the cost) is expired. **Verified.**
- **No production deployment of a post-quantum MLS suite was found.**

## Libraries

| Library | Language | Licence | Post-quantum | Audit | Mark |
| --- | --- | --- | --- | --- | --- |
| OpenMLS | Rust; a WASM build exists, "not tested" | MIT | suites behind a feature flag in the 0.10 line; its changelog lists 0.10.0 (2026-11-23), crates.io showed 0.10.0-rc.2 on 2026-12-08; groups on those suites do not interoperate with 0.9 | none found | verified, two reads that disagree on the release state |
| mls-rs (AWS Labs) | Rust; WASM; Swift and Kotlin through generated bindings | Apache-2.0 or MIT | none found | its README says it has had no full audit | verified |
| ts-mls | TypeScript | MIT | its README lists ML-KEM, X-Wing and ML-DSA suites | none; one author | verified |
| Go engines (`mls-go`, `go-mls`) | pure Go | MIT | none | none stated | verified |
| Wire core-crypto | Rust with Swift, Kotlin, TypeScript | GPL-3.0 | not stated | not found | verified |

**No one library carries a post-quantum MLS suite on the web, iPhone,
Android and no-cgo Go together**, and no Go engine has a post-quantum suite
(the post-quantum program's finding).

## Sizes that matter to us

- A push notification payload is 4,096 bytes on both Apple's and Google's
  services. **Verified.**
- One published measurement (OpenMLS with an X25519 plus ML-KEM-768 suite,
  April 2024): a key package of 2,669 bytes against 299, a welcome of 5,457
  against 716. **Verified**, an old measurement with no group size given.
- So a welcome or a large commit is fetched, never pushed.

## Federation: MIMI (read 2026-12-09)

MLS says nothing about several servers carrying one group, except that the
group needs one commit per epoch. The IETF's MIMI working group is the
effort to federate MLS rooms. As read on the datatracker on 2026-12-09:

- `draft-ietf-mimi-protocol` is at revision 07 (2026-11-02),
  `draft-ietf-mimi-arch` at 03, `draft-ietf-mimi-room-policy` at 04,
  `draft-ietf-mimi-content` at 10. None is in last call or with the IESG.
- Shape: each room is hosted by one hub provider that orders and fans out;
  follower providers serve their own users; consent before key packages
  are released; a hub "frank" so a recipient can prove what was sent; a
  well-known directory of endpoints.
- Its own text lists what it lacks: invitation flows, a concrete
  identifier syntax, user authentication, a threat model. Anti-spam is
  outside the charter.
- Draft 07 requires mutual TLS between providers with certificates for
  both domains. Let's Encrypt retired its last client-authentication
  profile on 2026-07-08; an individual draft
  (`draft-atwood-mimi-provider-auth-00`) proposes signed HTTP requests
  (RFC 9421) instead.
- One small open-source provider was found, named by its own author; no
  interoperability report.

The room protocol sketch follows MIMI's shape with its own profile and
claims no conformance. Detail and sources: appendix H of
`docs/research/chat-protocol-2026-12-09/`.

## Surprises

- "Hybrid" in the draft means the key agreement. Authentication stays
  classical unless one of the three ML-DSA suites is chosen.
- A delivery service that acknowledges a commit and then loses it can leave
  members in different epochs. Nothing in MLS repairs that; the application
  must.
- An agent or bot in an MLS group is an ordinary member with keys. Whoever
  runs it reads what it reads. Wire's Apps work this way.
- Export rules treat an app that ships its own implementation of standard
  algorithms differently from one that uses only the operating system's;
  see the App Store appendix of the report. A lawyer decides.
